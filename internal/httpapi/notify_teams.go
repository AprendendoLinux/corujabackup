package httpapi

// Notificações por equipe (0.0.90): destinatários, remetentes e resumos têm equipe (team_id; 0 = do sistema, do
// administrador). Quem enxerga todas as equipes vê tudo; o operador de uma equipe vê e cadastra só os itens dela. Um
// destinatário de equipe só pode ser responsável por máquinas e jobs da equipe (os do sistema, por qualquer um); ao
// gravar os responsáveis, os vínculos que a pessoa não enxerga (os destinatários do administrador) são mantidos. Um
// resumo de equipe só tem destinatários dela. Sem remetente próprio, a equipe manda pelo padrão do sistema, sem ver a
// configuração dele.

import (
	"context"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// seesTeam: o item desta equipe (0 = do sistema) está no escopo.
func seesTeam(sc store.Scope, team int64) bool {
	return sc.All || (team > 0 && sc.Teams[team])
}

// channelFits: o destinatário pode ser ligado a algo desta equipe (o do sistema serve para qualquer um).
func channelFits(c store.Channel, team int64) bool {
	return c.TeamID == 0 || c.TeamID == team
}

// agentTeam devolve a equipe de um agente (0 = sem equipe).
func (s *Server) agentTeam(ctx context.Context, agentID int64) int64 {
	a, err := s.Store.AgentByID(ctx, agentID)
	if err != nil {
		return 0
	}
	return a.TeamID
}

// jobTeam devolve a equipe do agente de um job.
func (s *Server) jobTeam(ctx context.Context, jobID int64) int64 {
	j, err := s.Store.GetJob(ctx, jobID)
	if err != nil {
		return 0
	}
	return s.agentTeam(ctx, j.AgentID)
}

// hiddenChannels devolve, de uma lista de destinatários já gravada, os que a pessoa não enxerga: continuam ligados
// quando ela grava a lista dela (o operador não tira os destinatários do administrador sem saber que existem).
func (s *Server) hiddenChannels(ctx context.Context, sc store.Scope, ids []int64) []int64 {
	if sc.All {
		return nil
	}
	out := []int64{}
	for _, id := range ids {
		c, err := s.Store.GetChannel(ctx, id)
		if err == nil && !seesTeam(sc, c.TeamID) {
			out = append(out, id)
		}
	}
	return out
}

// visibleChannelIDs filtra uma lista de destinatários pelo escopo.
func (s *Server) visibleChannelIDs(ctx context.Context, sc store.Scope, ids []int64) []int64 {
	if sc.All {
		return ids
	}
	out := []int64{}
	for _, id := range ids {
		c, err := s.Store.GetChannel(ctx, id)
		if err == nil && seesTeam(sc, c.TeamID) {
			out = append(out, id)
		}
	}
	return out
}
