package store

import (
	"context"
	"sort"
	"strings"
)

// Eventos que um destinatário de um agente pode receber (0.0.84).
var AgentEvents = []string{"offline", "failed", "warning", "ok"}

// AgentLink liga um destinatário a um agente. Events nil = segue a estratégia (o comportamento até a 0.0.83).
type AgentLink struct {
	AgentID   int64    `json:"agent_id"`
	ChannelID int64    `json:"channel_id"`
	Events    []string `json:"events"`
}

// Wants diz se o vínculo recebe o evento; strategy são os eventos a cada job que valem para o job (vínculo que segue a
// estratégia: esses e o offline).
func (l AgentLink) Wants(ev string, strategy []string) bool {
	list := l.Events
	if list == nil {
		list = append([]string{"offline"}, strategy...)
	}
	for _, x := range list {
		if x == ev {
			return true
		}
	}
	return false
}

func joinEvents(ev []string) string { return strings.Join(ev, ",") }

func splitEvents(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func (s *Store) scanLinks(ctx context.Context, q string, args ...any) ([]AgentLink, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentLink{}
	for rows.Next() {
		var l AgentLink
		var ev string
		if err := rows.Scan(&l.AgentID, &l.ChannelID, &ev); err != nil {
			return nil, err
		}
		l.Events = splitEvents(ev)
		out = append(out, l)
	}
	return out, rows.Err()
}

// AgentLinks devolve os destinatários de um agente, com o que cada um recebe.
func (s *Store) AgentLinks(ctx context.Context, agentID int64) ([]AgentLink, error) {
	return s.scanLinks(ctx, "SELECT agent_id, channel_id, events FROM agent_notify WHERE agent_id=? ORDER BY channel_id", agentID)
}

// AllAgentLinks devolve todos os vínculos entre agentes e destinatários.
func (s *Store) AllAgentLinks(ctx context.Context) ([]AgentLink, error) {
	return s.scanLinks(ctx, "SELECT agent_id, channel_id, events FROM agent_notify ORDER BY agent_id, channel_id")
}

// setLinks troca os vínculos de um agente (by="agent_id") ou de um destinatário (by="channel_id").
func (s *Store) setLinks(ctx context.Context, by string, id int64, links []AgentLink) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_notify WHERE "+by+"=?", id); err != nil {
		return err
	}
	seen := map[[2]int64]bool{}
	for _, l := range links {
		k := [2]int64{l.AgentID, l.ChannelID}
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_notify (agent_id, channel_id, events) VALUES (?,?,?)", l.AgentID, l.ChannelID, joinEvents(l.Events)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetAgentLinks troca os destinatários de um agente.
func (s *Store) SetAgentLinks(ctx context.Context, agentID int64, links []AgentLink) error {
	for i := range links {
		links[i].AgentID = agentID
	}
	return s.setLinks(ctx, "agent_id", agentID, links)
}

// SetChannelLinks troca os agentes de que um destinatário é responsável.
func (s *Store) SetChannelLinks(ctx context.Context, channelID int64, links []AgentLink) error {
	for i := range links {
		links[i].ChannelID = channelID
	}
	return s.setLinks(ctx, "channel_id", channelID, links)
}

// AgentNotify devolve as listas de destinatários de um agente (ordenadas).
func (s *Store) AgentNotify(ctx context.Context, agentID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT channel_id FROM agent_notify WHERE agent_id=? ORDER BY channel_id", agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AllAgentNotify devolve as listas de destinatários de cada agente que tem alguma.
func (s *Store) AllAgentNotify(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT agent_id, channel_id FROM agent_notify ORDER BY agent_id, channel_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var a, c int64
		if err := rows.Scan(&a, &c); err != nil {
			return nil, err
		}
		out[a] = append(out[a], c)
	}
	return out, rows.Err()
}

// SetAgentNotify troca as listas de destinatários de um agente (formato até a 0.0.83: só os ids). Os que continuam
// mantêm o que recebem; os novos seguem a estratégia.
func (s *Store) SetAgentNotify(ctx context.Context, agentID int64, channelIDs []int64) error {
	old, err := s.AgentLinks(ctx, agentID)
	if err != nil {
		return err
	}
	keep := map[int64][]string{}
	for _, l := range old {
		keep[l.ChannelID] = l.Events
	}
	ids := append([]int64(nil), channelIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	links := make([]AgentLink, 0, len(ids))
	for _, id := range ids {
		links = append(links, AgentLink{ChannelID: id, Events: keep[id]})
	}
	return s.SetAgentLinks(ctx, agentID, links)
}
