package store

import (
	"context"
	"sort"
)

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

// SetAgentNotify troca as listas de destinatários de um agente (vazio = nenhuma).
func (s *Store) SetAgentNotify(ctx context.Context, agentID int64, channelIDs []int64) error {
	ids := append([]int64(nil), channelIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_notify WHERE agent_id=?", agentID); err != nil {
		return err
	}
	for i, id := range ids {
		if i > 0 && ids[i-1] == id {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_notify (agent_id, channel_id) VALUES (?,?)", agentID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
