package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// destTestIn é o pedido de teste de um storage de rede. O storage é o salvo (id) ou um equipamento novo (config); as
// credenciais vêm do acesso salvo (access_id), das informadas (access; numa edição, senha vazia = a atual) ou do único
// acesso do storage. Com write, o teste é o de gravação (como num backup) no local informado (share/base); sem write, só o
// acesso: entra no equipamento e lista os compartilhamentos (SMB) ou as exportações (NFS).
type destTestIn struct {
	AgentID  int64           `json:"agent_id"`
	ID       int64           `json:"id"`
	AccessID int64           `json:"access_id"`
	Config   netdest.Config  `json:"config"`
	Access   *netdest.Access `json:"access"`
	Share    string          `json:"share"`
	Base     string          `json:"base"`
	Write    bool            `json:"write"`
}

// composeTest monta a configuração completa de um teste (veja destTestIn).
func (s *Server) composeTest(r *http.Request, in destTestIn) (*netdest.Config, int, string) {
	loc := netdest.Location{Share: in.Share, Base: in.Base}
	if in.ID > 0 && !store.ScopeFrom(r.Context()).Cloud(in.ID) { // 0.0.88: storage salvo de outra equipe
		return nil, 404, "storage não encontrado"
	}
	if in.ID > 0 {
		if s.Clouds == nil {
			return nil, 503, "indisponível"
		}
		if in.Access == nil {
			cfg, err := s.Clouds.Compose(r.Context(), in.ID, in.AccessID, loc)
			if err != nil {
				return nil, 422, err.Error()
			}
			if cfg == nil {
				return nil, 404, "storage não encontrado"
			}
			return cfg, 0, ""
		}
		eq, err := s.Clouds.DestConfig(r.Context(), in.ID)
		if err != nil || eq == nil {
			return nil, 404, "storage não encontrado"
		}
		acc := *in.Access
		if in.AccessID > 0 {
			if _, err := s.Clouds.Compose(r.Context(), in.ID, in.AccessID, loc); err != nil { // o acesso é deste storage?
				return nil, 422, err.Error()
			}
			if acc, err = s.Clouds.MergedAccess(r.Context(), in.AccessID, acc); err != nil {
				return nil, 404, "acesso não encontrado"
			}
		}
		cfg := netdest.Join(*eq, acc, loc)
		return &cfg, 0, ""
	}
	var acc netdest.Access
	if in.Access != nil {
		acc = *in.Access
	} else { // pedido no formato antigo: tudo junto em config
		_, acc, _ = in.Config.Split()
	}
	cfg := netdest.Join(in.Config, acc, loc)
	if in.Access == nil && !in.Write {
		cfg = in.Config
	}
	return &cfg, 0, ""
}

// testDestination pede a um agente que teste o storage (é ele quem alcança a rede). As credenciais salvas não voltam para
// o navegador.
func (s *Server) testDestination(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	var in destTestIn
	if !decode(w, r, &in) {
		return
	}
	if in.AgentID <= 0 {
		writeErr(w, 400, "escolha o agente que vai testar o storage")
		return
	}
	cfg, code, msg := s.composeTest(r, in)
	if cfg == nil {
		writeErr(w, code, msg)
		return
	}
	accessOnly := !in.Write && netdest.UsesAccesses(cfg.Type)
	var err error
	if accessOnly {
		err = cfg.NormalizeNoLocation()
	} else {
		err = cfg.Normalize()
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if msg := s.destAgentCheckID(r.Context(), cfg, in.AgentID); msg != "" {
		writeErr(w, 422, msg)
		return
	}
	payload, _ := json.Marshal(cfg)
	if accessOnly {
		s.agentCallNewer(w, r, in.AgentID, "dest_access_test", payload, 70*time.Second, "testar o acesso e listar os compartilhamentos")
		return
	}
	s.agentCall(w, r, in.AgentID, "dest_test", payload, 85*time.Second)
}

// browseDestination navega pelas pastas de um storage de rede (SFTP) antes de salvá-lo, ou de um salvo (id): o agente
// entra com o acesso e lista as subpastas de base (vazio = a pasta inicial do usuário; começando por "/", absoluta).
func (s *Server) browseDestination(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	var in destTestIn
	if !decode(w, r, &in) {
		return
	}
	if in.AgentID <= 0 {
		writeErr(w, 400, "escolha o agente que vai acessar o storage")
		return
	}
	in.Write = true // a configuração completa (com as credenciais), como no teste de gravação
	cfg, code, msg := s.composeTest(r, in)
	if cfg == nil {
		writeErr(w, code, msg)
		return
	}
	if cfg.Type != netdest.TypeSFTP {
		writeErr(w, 409, "a navegação no cadastro vale para storages SFTP")
		return
	}
	if err := cfg.Normalize(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if cfg.HostKey == "" {
		writeErr(w, 400, "teste o storage e confirme a impressão digital do servidor antes de navegar")
		return
	}
	if msg := s.destAgentCheckID(r.Context(), cfg, in.AgentID); msg != "" {
		writeErr(w, 422, msg)
		return
	}
	payload, _ := json.Marshal(struct {
		Config netdest.Config `json:"config"`
		Path   string         `json:"path"`
	}{*cfg, ""})
	s.agentCall(w, r, in.AgentID, "dest_folders", payload, 60*time.Second)
}

// agentCallNewer é o agentCall de uma função nova do agente (0.0.39): num agente antigo, explica o que atualizar.
func (s *Server) agentCallNewer(w http.ResponseWriter, r *http.Request, agentID int64, kind string, payload []byte, timeout time.Duration, what string) {
	if s.Agents == nil {
		writeErr(w, 503, "canal dos agentes indisponível")
		return
	}
	out, err := s.Agents.Call(r.Context(), agentID, kind, payload, timeout)
	if err != nil && strings.HasPrefix(err.Error(), "chamada desconhecida") {
		name := "o agente"
		if a, aerr := s.Store.AgentByID(r.Context(), agentID); aerr == nil {
			name = "o agente " + a.Name
		}
		writeErr(w, 422, name+" é de uma versão antiga: atualize-o para a 0.0.39 ou mais nova para "+what)
		return
	}
	switch {
	case errors.Is(err, agentsrv.ErrOutOfScope):
		writeErr(w, 404, "agente não encontrado")
	case errors.Is(err, agentsrv.ErrOffline):
		writeErr(w, 409, "o agente está offline")
	case err != nil:
		writeErr(w, 422, err.Error())
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(out)
	}
}

type accessIn struct {
	Label  string          `json:"label"`
	Access *netdest.Access `json:"access"`
}

func cleanAccessLabel(l string) (string, bool) {
	l = strings.TrimSpace(l)
	return l, cloudNameRE.MatchString(l)
}

const accessLabelErr = "rótulo do acesso inválido: use 2 a 100 caracteres (letras, números, espaço, ponto, hífen ou sublinhado)"

func (s *Server) createDestination(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if s.Clouds == nil {
		writeErr(w, 503, "indisponível")
		return
	}
	var in struct {
		Name   string         `json:"name"`
		Config netdest.Config `json:"config"`
		TeamID int64          `json:"team_id"` // 0.0.88: a equipe do storage novo
		accessIn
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
	var acc netdest.Access
	if in.Access != nil {
		acc = *in.Access
	} else {
		_, acc, _ = in.Config.Split() // formato antigo: credenciais junto da configuração
	}
	label := ""
	if netdest.UsesAccesses(in.Config.Type) {
		var ok bool
		if label, ok = cleanAccessLabel(in.Label); !ok {
			writeErr(w, 400, accessLabelErr)
			return
		}
	}
	id, _, err := s.Clouds.CreateDestination(r.Context(), in.Name, in.Config, label, acc)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe um storage com esse nome")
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
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "destination.created", in.Name+" ("+in.Config.Type+")", s.clientIP(r))
	writeJSON(w, 201, map[string]any{"id": id})
}

// netAccount confere que {id} é um storage de rede com acessos e devolve a conta.
func (s *Server) netAccount(w http.ResponseWriter, r *http.Request) (*store.CloudAccount, bool) {
	id, ok := pathID(r)
	if !ok || s.Clouds == nil {
		writeErr(w, 400, "id inválido")
		return nil, false
	}
	a, err := s.Store.GetCloud(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "storage não encontrado")
		return nil, false
	}
	if !netdest.UsesAccesses(a.Type) {
		writeErr(w, 409, "este storage não tem acessos")
		return nil, false
	}
	return a, true
}

// accessOf lê {aid} e confere que o acesso é do storage.
func (s *Server) accessOf(w http.ResponseWriter, r *http.Request, accountID int64) (*store.DestAccess, bool) {
	aid, err := strconv.ParseInt(r.PathValue("aid"), 10, 64)
	if err != nil || aid < 1 {
		writeErr(w, 400, "acesso inválido")
		return nil, false
	}
	a, err := s.Store.GetAccess(r.Context(), aid)
	if err != nil || a.AccountID != accountID {
		writeErr(w, 404, "acesso não encontrado")
		return nil, false
	}
	return a, true
}

func (s *Server) listAccesses(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	acc, ok := s.netAccount(w, r)
	if !ok {
		return
	}
	list, err := s.Store.ListAccesses(r.Context(), acc.ID)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, map[string]any{"accesses": list})
}

func (s *Server) createAccess(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	acc, ok := s.netAccount(w, r)
	if !ok {
		return
	}
	var in accessIn
	if !decode(w, r, &in) {
		return
	}
	label, ok := cleanAccessLabel(in.Label)
	if !ok {
		writeErr(w, 400, accessLabelErr)
		return
	}
	if in.Access == nil {
		writeErr(w, 400, "informe as credenciais do acesso")
		return
	}
	id, err := s.Clouds.AddAccess(r.Context(), acc.ID, label, *in.Access)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe um acesso com esse rótulo neste storage")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "destination.access_created", acc.Name+" / "+label, s.clientIP(r))
	writeJSON(w, 201, map[string]any{"id": id})
}

func (s *Server) updateAccess(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	acc, ok := s.netAccount(w, r)
	if !ok {
		return
	}
	cur, ok := s.accessOf(w, r, acc.ID)
	if !ok {
		return
	}
	var in accessIn
	if !decode(w, r, &in) {
		return
	}
	label, ok := cleanAccessLabel(in.Label)
	if !ok {
		writeErr(w, 400, accessLabelErr)
		return
	}
	err := s.Clouds.UpdateAccess(r.Context(), cur.ID, label, in.Access)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe um acesso com esse rótulo neste storage")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.Access != nil { // credenciais novas: os agentes dos jobs que usam este acesso recebem a configuração de novo
		s.pushJobsOfAccount(r.Context(), acc.ID)
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "destination.access_updated", acc.Name+" / "+label, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteAccess(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	acc, ok := s.netAccount(w, r)
	if !ok {
		return
	}
	cur, ok := s.accessOf(w, r, acc.ID)
	if !ok {
		return
	}
	if err := s.Clouds.DeleteAccess(r.Context(), cur.ID); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "destination.access_deleted", acc.Name+" / "+cur.Label, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// destShares lista os compartilhamentos (SMB) ou as exportações (NFS) que um acesso enxerga, pelo agente do job.
func (s *Server) destShares(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Clouds == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	q := r.URL.Query()
	agentID, err := strconv.ParseInt(q.Get("agent_id"), 10, 64)
	if err != nil || agentID < 1 {
		writeErr(w, 400, "escolha o agente do job")
		return
	}
	accessID, _ := strconv.ParseInt(q.Get("access_id"), 10, 64)
	cfg, err := s.Clouds.Compose(r.Context(), id, accessID, netdest.Location{})
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	if cfg == nil || !netdest.HasLocation(cfg.Type) {
		writeErr(w, 409, "este storage não tem compartilhamentos")
		return
	}
	if err := cfg.NormalizeNoLocation(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	payload, _ := json.Marshal(cfg)
	s.agentCallNewer(w, r, agentID, "dest_access_test", payload, 70*time.Second, "listar os compartilhamentos (ou digite o nome)")
}

// destWriteTest é o "Testar gravação" do job: o agente do job grava, relê, renomeia e apaga um arquivo pequeno na pasta
// final do job (acesso + compartilhamento + pasta base + pasta do job, criando as pastas que faltarem), como num backup.
func (s *Server) destWriteTest(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Clouds == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	var in struct {
		AgentID  int64  `json:"agent_id"`
		AccessID int64  `json:"access_id"`
		Share    string `json:"share"`
		Base     string `json:"base"`
		Folder   string `json:"folder"`
		JobName  string `json:"job_name"`
	}
	if !decode(w, r, &in) {
		return
	}
	ag, err := s.Store.AgentByID(r.Context(), in.AgentID)
	if err != nil || !store.ScopeFrom(r.Context()).Agent(in.AgentID) { // fora da equipe, igual a inexistente (0.0.87)
		writeErr(w, 400, "escolha o agente do job: é ele que grava no storage")
		return
	}
	cfg, err := s.Clouds.Compose(r.Context(), id, in.AccessID, netdest.Location{Share: in.Share, Base: in.Base})
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	if cfg == nil {
		writeErr(w, 409, "o teste de gravação vale para storages de rede e pasta local (as nuvens são testadas na tela Storages)")
		return
	}
	folder := strings.TrimSpace(in.Folder)
	if folder == "" {
		if strings.TrimSpace(in.JobName) == "" {
			writeErr(w, 400, "dê um nome ao job (a pasta automática usa o nome dele) ou escolha a pasta no storage")
			return
		}
		folder = autoCloudFolder(ag.Name, in.JobName)
	}
	if folder, err = cloud.CleanFolder(folder); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := cfg.Normalize(); err != nil { // valida compartilhamento e pasta base antes de juntar a pasta do job
		if netdest.HasLocation(cfg.Type) && strings.TrimSpace(in.Share) == "" {
			writeErr(w, 400, "escolha o compartilhamento, a exportação NFS ou o bucket antes de testar")
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	cfg.BasePath = path.Join(cfg.BasePath, folder)
	if err := cfg.Normalize(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if msg := destAgentCheck(cfg, ag); msg != "" {
		writeErr(w, 422, msg)
		return
	}
	payload, _ := json.Marshal(cfg)
	s.agentCall(w, r, ag.ID, "dest_test", payload, 85*time.Second)
}

// pushJobsOfAccount reenvia a definição dos jobs que usam um storage aos agentes deles (credenciais ou endereço mudaram).
func (s *Server) pushJobsOfAccount(ctx context.Context, accountID int64) {
	jobs, err := s.Store.ListJobs(ctx)
	if err != nil {
		return
	}
	seen := map[int64]bool{}
	for _, j := range jobs {
		if j.CloudAccountID != nil && *j.CloudAccountID == accountID && !seen[j.AgentID] {
			seen[j.AgentID] = true
			s.pushAgent(ctx, j.AgentID)
		}
	}
}

// fetchRun pede ao agente que traga do destino de rede o arquivo de uma execução (para extrair ou copiar).
func (s *Server) fetchRun(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok {
		return
	}
	if job.CloudAccountID == nil || s.Clouds == nil || run.CloudStatus != "ok" || run.CloudPath == "" {
		writeErr(w, 409, "esta execução não tem cópia conferida no destino")
		return
	}
	if d, err := s.Clouds.DestConfig(r.Context(), *job.CloudAccountID); err != nil || d == nil {
		writeErr(w, 409, "o destino deste job não é um destino de rede")
		return
	}
	_, name := path.Split(run.CloudPath)
	err := s.Agents.Action(run.AgentID, &pb.AgentAction{Kind: "fetch", RunUid: run.UID, JobId: job.ID, FileName: name, Subdir: job.DestSubdir, Sha256: run.SHA256})
	if s.actionErr(w, err) {
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "run.fetch", run.JobName+" / "+name, s.clientIP(r))
	writeJSON(w, 202, map[string]bool{"ok": true})
}

// versionAtLeast compara versões "X.Y.Z" (ignora sufixos como -dev). Versão ilegível conta como recente.
func versionAtLeast(v string, want [3]int) bool {
	v, _, _ = strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "-")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return true
	}
	for i := range 3 {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return true
		}
		if n != want[i] {
			return n > want[i]
		}
	}
	return true
}

// destAgentCheck recusa storages que o agente ainda não entende (um agente antigo ignoraria a pasta escolhida e
// gravaria em outro lugar).
func destAgentCheck(cfg *netdest.Config, a *store.Agent) string {
	if cfg == nil || a == nil {
		return ""
	}
	if cfg.Type == netdest.TypeS3 && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, [3]int{0, 0, 45}) {
		return "o agente " + a.Name + " (versão " + a.AgentVersion + ") não suporta storages S3: atualize-o para a versão 0.0.45 ou mais nova"
	}
	newer := cfg.Type == netdest.TypeNFS || (cfg.Type == netdest.TypeLocal && cfg.Path != "")
	if newer && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, [3]int{0, 0, 19}) {
		kind := "NFS"
		if cfg.Type == netdest.TypeLocal {
			kind = "pasta local escolhida"
		}
		return "o agente " + a.Name + " (versão " + a.AgentVersion + ") não suporta storages " + kind + ": atualize-o para a versão 0.0.19 ou mais nova"
	}
	return ""
}

func (s *Server) destAgentCheckID(ctx context.Context, cfg *netdest.Config, agentID int64) string {
	a, err := s.Store.AgentByID(ctx, agentID)
	if err != nil || !store.ScopeFrom(ctx).Agent(agentID) {
		return "" // fora da equipe, igual a inexistente (0.0.87): o canal dos agentes responde 404 em seguida
	}
	return destAgentCheck(cfg, a)
}
