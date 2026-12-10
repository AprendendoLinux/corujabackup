package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Espaço dos storages de rede (0.0.63): quem alcança o storage é o agente, então o Server pede a medição a um agente
// conectado que já grava nele, pelo mesmo acesso e na mesma pasta do job (é o caminho que comprovadamente funciona: um
// NFS pode liberar só alguns IPs). O total e o usado ficam em cloud_accounts (quota_total/quota_used), como a cota das
// nuvens, e alimentam a barra de ocupação da tela de Storages, o relatório e o aviso de storage quase cheio.

const spaceEvery = 15 * time.Minute

var errNoSpaceAgent = errors.New("nenhum agente conectado grava neste storage agora")

// spaceMeasurable diz se o tipo de storage tem espaço para medir: o S3 não tem teto e o FTP não informa.
func spaceMeasurable(typ string) bool {
	return netdest.Is(typ) && typ != netdest.TypeS3 && typ != netdest.TypeFTP
}

// TrackSpace mede o espaço dos storages de rede 1 minuto depois de subir e, depois, a cada 15 minutos.
func (s *Server) TrackSpace(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.refreshSpaces(ctx)
		t.Reset(spaceEvery)
	}
}

func (s *Server) refreshSpaces(ctx context.Context) {
	if s.Agents == nil || s.Clouds == nil {
		return
	}
	accounts, err := s.Store.ListClouds(ctx)
	if err != nil {
		return
	}
	jobs, err := s.Store.ListJobs(ctx)
	if err != nil {
		return
	}
	for _, a := range accounts {
		if !spaceMeasurable(a.Type) {
			continue
		}
		if err := s.refreshSpace(ctx, a.ID, jobs); err != nil && !errors.Is(err, errNoSpaceAgent) {
			slog.Debug("espaço do storage não medido", "storage", a.Name, "erro", err.Error())
		}
	}
}

// refreshSpace mede um storage pelo primeiro job que der certo (agente conectado, acesso e pasta do job).
func (s *Server) refreshSpace(ctx context.Context, id int64, jobs []store.Job) error {
	online := s.Agents.Online()
	tried := map[string]bool{}
	var last error = errNoSpaceAgent
	for _, j := range jobs {
		if j.CloudAccountID == nil || *j.CloudAccountID != id || j.Kind == kindGroup {
			continue
		}
		if _, ok := online[j.AgentID]; !ok {
			continue
		}
		var acc int64
		if j.DestAccessID != nil {
			acc = *j.DestAccessID
		}
		key := fmt.Sprintf("%d|%d|%s|%s", j.AgentID, acc, j.DestShare, j.DestBase)
		if tried[key] {
			continue
		}
		tried[key] = true
		cfg, err := s.Clouds.Compose(ctx, id, acc, netdest.Location{Share: j.DestShare, Base: j.DestBase})
		if err != nil || cfg == nil {
			continue
		}
		if err := cfg.Normalize(); err != nil {
			continue
		}
		if msg := s.destAgentCheckID(ctx, cfg, j.AgentID); msg != "" {
			continue
		}
		payload, _ := json.Marshal(cfg)
		out, err := s.Agents.Call(ctx, j.AgentID, "dest_space", payload, 50*time.Second)
		if err != nil {
			if strings.HasPrefix(err.Error(), "chamada desconhecida") {
				err = errors.New("o agente é anterior à 0.0.63 e não mede o espaço: atualize-o")
			}
			last = err
			continue
		}
		var r struct {
			Total int64 `json:"total"`
			Free  int64 `json:"free"`
		}
		if json.Unmarshal(out, &r) != nil || r.Total <= 0 {
			continue
		}
		if r.Free > r.Total {
			r.Free = r.Total
		}
		return s.Store.SetCloudQuota(ctx, id, r.Total, r.Total-r.Free)
	}
	return last
}

// spaceNow mede o espaço de um storage na hora (botão "atualizar" da barra).
func (s *Server) spaceNow(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	a, err := s.Store.GetCloud(r.Context(), id)
	if err != nil || a == nil {
		writeErr(w, 404, "storage não encontrado")
		return
	}
	if !spaceMeasurable(a.Type) {
		writeErr(w, 409, "este tipo de storage não informa o espaço")
		return
	}
	if s.Agents == nil || s.Clouds == nil {
		writeErr(w, 503, "canal dos agentes indisponível")
		return
	}
	jobs, err := s.Store.ListJobs(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.refreshSpace(r.Context(), id, jobs); err != nil {
		if errors.Is(err, agentsrv.ErrOffline) {
			err = errNoSpaceAgent
		}
		writeErr(w, 422, "não foi possível medir o espaço: "+err.Error())
		return
	}
	a, _ = s.Store.GetCloud(r.Context(), id)
	writeJSON(w, 200, map[string]any{"quota_total": a.QuotaTotal, "quota_used": a.QuotaUsed, "quota_checked_at": a.QuotaCheckedAt})
}
