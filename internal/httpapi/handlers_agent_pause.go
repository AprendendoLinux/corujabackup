package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Aviso de offline por agente e pausa do servidor (0.0.70).
//
// Servidores que são desligados de propósito, sem rotina (os backups deles são feitos com "Executar agora"), podem ficar
// sem o aviso de offline. Um servidor em manutenção (ex.: com defeito) pode ser pausado: os jobs dele saem da agenda (sem
// backups automáticos nem "perdidos") e ficar offline não avisa; "Retomar" devolve tudo como estava, sem cobrar como
// perdidos os horários do tempo em que esteve pausado. Em ambos, "Executar agora" continua funcionando.

// setAgentOfflineAlert liga ou desliga o aviso de offline do agente: {"enabled": false}.
func (s *Server) setAgentOfflineAlert(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		writeErr(w, 400, "informe se o aviso fica ligado (enabled)")
		return
	}
	ctx := r.Context()
	a, err := s.Store.AgentByID(ctx, id)
	if err != nil {
		writeErr(w, 404, "agente não encontrado")
		return
	}
	if err := s.Store.SetAgentOfflineAlert(ctx, id, *in.Enabled); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	what := "ligado"
	if !*in.Enabled {
		what = "desligado (máquina desligada de propósito)"
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "agent.offline_alert", a.Name+": aviso de offline "+what, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"offline_alert": *in.Enabled})
}

// pauseAgent põe o servidor em manutenção.
func (s *Server) pauseAgent(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.pauseOrResume(w, r, cu, true)
}

// resumeAgent tira o servidor da manutenção.
func (s *Server) resumeAgent(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.pauseOrResume(w, r, cu, false)
}

func (s *Server) pauseOrResume(w http.ResponseWriter, r *http.Request, cu *ctxUser, pause bool) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	ctx := r.Context()
	a, err := s.Store.AgentByID(ctx, id)
	if err != nil {
		writeErr(w, 404, "agente não encontrado")
		return
	}
	if a.RevokedAt != nil {
		writeErr(w, 409, "este agente foi revogado")
		return
	}
	now := s.clock()
	action, detail := "agent.resume", a.Name+": retomado (os jobs voltam à agenda)"
	if pause {
		action, detail = "agent.pause", a.Name+": pausado (jobs fora da agenda, sem aviso de offline)"
		err = s.Store.PauseAgent(ctx, id, cu.User.Username, now)
	} else {
		err = s.Store.ResumeAgent(ctx, id, now)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "agente não encontrado")
			return
		}
		writeErr(w, 500, "erro interno")
		return
	}
	if s.Agents != nil {
		s.Agents.PushJobs(context.WithoutCancel(ctx), id) // online: a agenda nova vale na hora; offline, ele a recebe ao reconectar
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, action, detail, s.clientIP(r))
	a, _ = s.Store.AgentByID(ctx, id)
	writeJSON(w, 200, a)
}
