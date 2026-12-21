package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/cloudmgr"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

var cloudNameRE = regexp.MustCompile(`^[\p{L}\p{N}._(][\p{L}\p{N}._ ()&,'-]{1,99}$`)

type cloudView struct {
	store.CloudAccount
	Jobs     int                `json:"jobs"`
	Popup    bool               `json:"popup"`
	Accesses []store.DestAccess `json:"accesses,omitempty"` // storages de rede: os acessos (sem segredos)
	TeamIDs  []int64            `json:"team_ids"`           // as equipes do storage (0.0.87)
}

func (s *Server) listClouds(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	accs, err := s.Store.ListClouds(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	byAccount := map[int64][]store.DestAccess{}
	if list, err := s.Store.ListAccesses(r.Context(), 0); err == nil {
		for _, x := range list {
			byAccount[x.AccountID] = append(byAccount[x.AccountID], x)
		}
	}
	teams, _ := s.Store.CloudTeams(r.Context())
	var seen map[int64]int // quem não enxerga tudo: só os jobs dos agentes dele contam
	if !cu.Scope.All {
		seen = map[int64]int{}
		copies, _ := s.Store.AllJobCopies(r.Context())
		if jobs, err := s.Store.ListJobs(r.Context()); err == nil {
			for _, j := range jobs { // a mesma conta de JobsUsingCloud: o storage principal ou uma cópia
				if !cu.Scope.Agent(j.AgentID) {
					continue
				}
				uses := map[int64]bool{}
				if j.CloudAccountID != nil {
					uses[*j.CloudAccountID] = true
				}
				for _, c := range copies[j.ID] {
					uses[c.CloudAccountID] = true
				}
				for c := range uses {
					seen[c]++
				}
			}
		}
	}
	out := make([]cloudView, 0, len(accs))
	for _, a := range accs {
		if !cu.Scope.Cloud(a.ID) {
			continue
		}
		n, _ := s.Store.JobsUsingCloud(r.Context(), a.ID)
		if seen != nil {
			n = seen[a.ID]
		}
		v := cloudView{a, n, s.Clouds != nil && s.Clouds.UsesPopup(r.Context(), a.ID), nil, teams[a.ID]}
		if v.TeamIDs == nil {
			v.TeamIDs = []int64{}
		}
		if !cu.Scope.All {
			v.TeamIDs = []int64{} // as outras equipes que usam o storage não aparecem
		}
		if netdest.UsesAccesses(a.Type) {
			v.Accesses = byAccount[a.ID]
			if v.Accesses == nil {
				v.Accesses = []store.DestAccess{}
			}
		}
		out = append(out, v)
	}
	writeJSON(w, 200, map[string]any{"accounts": out, "defaults": map[string]any{"gdrive": cloud.HasDefaultApp(cloud.TypeGDrive), "gdrive_web": cloud.HasWebApp(cloud.TypeGDrive), "onedrive_web": cloud.HasWebApp(cloud.TypeOneDrive), "dropbox_web": cloud.HasWebApp(cloud.TypeDropbox), "broker": cloud.BrokerURL()}})
}

func deviceView(d *cloud.Device) map[string]any {
	if d == nil {
		return nil
	}
	return map[string]any{"user_code": d.UserCode, "verification_uri": d.VerificationURI, "expires_at": d.ExpiresAt, "interval": d.Interval}
}

func (s *Server) createCloud(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if s.Clouds == nil {
		writeErr(w, 503, "nuvem indisponível")
		return
	}
	var in struct {
		Name         string `json:"name"`
		Type         string `json:"type"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		Tenant       string `json:"tenant"`
		DriveID      string `json:"drive_id"`
		HardDelete   *bool  `json:"hard_delete"`
		TeamID       int64  `json:"team_id"` // 0.0.88: a equipe do storage novo
	}
	if !decode(w, r, &in) {
		return
	}
	team, msg := s.newItemTeam(r.Context(), cu, in.TeamID, "do storage")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !cloudNameRE.MatchString(in.Name) {
		writeErr(w, 400, "nome inválido: use 2 a 100 caracteres (letras, números, espaço, ponto, hífen ou sublinhado)")
		return
	}
	if in.Type != cloud.TypeOneDrive && in.Type != cloud.TypeGDrive {
		writeErr(w, 400, "tipo de nuvem inválido (onedrive ou gdrive)")
		return
	}
	hard := in.Type == cloud.TypeOneDrive // apagar de vez evita que a lixeira do OneDrive consuma cota
	if in.HardDelete != nil {
		hard = *in.HardDelete
	}
	cfg := cloudmgr.AccountConfig{ClientID: strings.TrimSpace(in.ClientID), ClientSecret: strings.TrimSpace(in.ClientSecret), Tenant: strings.TrimSpace(in.Tenant), DriveID: strings.TrimSpace(in.DriveID), HardDelete: hard}
	id, dev, err := s.Clouds.Create(r.Context(), in.Name, in.Type, cfg)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe uma conta de nuvem com esse nome")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.placeNewCloud(r.Context(), id, team); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "cloud.created", in.Name+" ("+in.Type+")", s.clientIP(r))
	writeJSON(w, 201, map[string]any{"id": id, "device": deviceView(dev)})
}

// pollCloud tenta concluir a autorização (a interface chama a cada poucos segundos até conectar).
func (s *Server) pollCloud(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Clouds == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	status, dev, err := s.Clouds.PollDevice(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "conta não encontrada")
		return
	}
	if err != nil {
		writeJSON(w, 200, map[string]any{"status": "error", "error": err.Error(), "device": deviceView(dev)})
		return
	}
	if status == "connected" {
		s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "cloud.connected", itoa64(id), s.clientIP(r))
	}
	writeJSON(w, 200, map[string]any{"status": status, "device": deviceView(dev)})
}

func (s *Server) reauthCloud(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Clouds == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	dev, err := s.Clouds.Reauthorize(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "conta não encontrada")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"device": deviceView(dev)})
}

func (s *Server) testCloud(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Clouds == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	label, q, err := s.Clouds.Test(r.Context(), id)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "account": label, "quota_total": q.Total, "quota_used": q.Used})
}

func (s *Server) deleteCloud(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	a, err := s.Store.GetCloud(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "conta não encontrada")
		return
	}
	if n, _ := s.Store.JobsUsingCloud(r.Context(), id); n > 0 {
		writeErr(w, 409, "há jobs usando esta conta; troque o destino deles antes de excluí-la")
		return
	}
	_ = s.Store.DeleteCloud(r.Context(), id)
	if s.Clouds != nil {
		s.Clouds.Invalidate(id)
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "cloud.deleted", a.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func itoa64(i int64) string { return strconv.FormatInt(i, 10) }

// beginCloudWeb inicia o login por popup: devolve o endereço do provedor para o navegador abrir.
func (s *Server) beginCloudWeb(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if s.Clouds == nil {
		writeErr(w, 503, "nuvem indisponível")
		return
	}
	var in struct {
		Name      string `json:"name"`
		Type      string `json:"type"`
		Origin    string `json:"origin"`
		AccountID int64  `json:"account_id"` // reautorização de uma conta existente
	}
	if !decode(w, r, &in) {
		return
	}
	var u, state string
	var err error
	if in.AccountID > 0 && !cu.Scope.Cloud(in.AccountID) { // 0.0.88: reautorizar só um storage da equipe
		writeErr(w, 404, "storage não encontrado")
		return
	}
	if in.AccountID > 0 {
		u, state, err = s.Clouds.BeginWebReauth(r.Context(), in.AccountID, in.Origin)
	} else {
		in.Name = strings.TrimSpace(in.Name)
		if !cloudNameRE.MatchString(in.Name) {
			writeErr(w, 400, "nome inválido: use 2 a 100 caracteres (letras, números, espaço, ponto, hífen ou sublinhado)")
			return
		}
		u, state, err = s.Clouds.BeginWeb(r.Context(), in.Name, in.Type, in.Origin)
	}
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe uma conta de nuvem com esse nome")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"url": u, "state": state})
}

// finishCloudWeb recebe o código entregue pela janela do popup e conclui a conexão.
func (s *Server) finishCloudWeb(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if s.Clouds == nil {
		writeErr(w, 503, "nuvem indisponível")
		return
	}
	var in struct {
		State  string `json:"state"`
		Code   string `json:"code"`
		TeamID int64  `json:"team_id"` // 0.0.88: a equipe do storage novo (numa reautorização, não muda nada)
	}
	if !decode(w, r, &in) {
		return
	}
	team, msg := s.newItemTeam(r.Context(), cu, in.TeamID, "do storage")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	id, err := s.Clouds.FinishWeb(r.Context(), in.State, in.Code)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !cu.Scope.Cloud(id) { // conta nova (ainda sem equipe) ou reautorização de uma visível
		if err := s.placeNewCloud(r.Context(), id, team); err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "cloud.connected", itoa64(id), s.clientIP(r))
	writeJSON(w, 201, map[string]any{"id": id})
}
