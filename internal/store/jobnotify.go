package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// JobNotify é o ajuste de notificação de um job: "default" (segue a estratégia), "custom" (eventos e listas próprios)
// ou "off" (não avisa a cada execução; o job continua no resumo consolidado).
type JobNotify struct {
	Mode       string   `json:"mode"`
	Events     []string `json:"events"`
	ChannelIDs []int64  `json:"channel_ids"`
}

func (s *Store) GetJobNotify(ctx context.Context, jobID int64) (JobNotify, error) {
	n := JobNotify{Mode: "default", Events: []string{}, ChannelIDs: []int64{}}
	var ev, ch string
	err := s.DB.QueryRowContext(ctx, "SELECT mode, events, channel_ids FROM job_notify WHERE job_id=?", jobID).Scan(&n.Mode, &ev, &ch)
	if errors.Is(err, sql.ErrNoRows) {
		return n, nil
	}
	if err != nil {
		return n, err
	}
	if ev != "" {
		n.Events = strings.Split(ev, ",")
	}
	_ = json.Unmarshal([]byte(ch), &n.ChannelIDs)
	if n.ChannelIDs == nil {
		n.ChannelIDs = []int64{}
	}
	return n, nil
}

// SetJobNotify grava o ajuste ("default" apaga a linha).
func (s *Store) SetJobNotify(ctx context.Context, jobID int64, n JobNotify) error {
	if n.Mode == "default" || n.Mode == "" {
		_, err := s.DB.ExecContext(ctx, "DELETE FROM job_notify WHERE job_id=?", jobID)
		return err
	}
	if n.ChannelIDs == nil {
		n.ChannelIDs = []int64{}
	}
	ch, _ := json.Marshal(n.ChannelIDs)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO job_notify (job_id, mode, events, channel_ids) VALUES (?,?,?,?)
  ON DUPLICATE KEY UPDATE mode=VALUES(mode), events=VALUES(events), channel_ids=VALUES(channel_ids)`, jobID, n.Mode, strings.Join(n.Events, ","), string(ch))
	return err
}

// ManagedRules devolve as regras gerenciadas de um tipo (os resumos consolidados podem ser vários), na ordem de criação.
func (s *Store) ManagedRules(ctx context.Context, kind string) ([]Rule, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+ruleCols+" FROM notification_rules WHERE managed=? ORDER BY id", kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ManagedRule devolve a regra gerenciada da estratégia (nil se ainda não existe).
func (s *Store) ManagedRule(ctx context.Context, kind string) (*Rule, error) {
	r, err := scanRule(s.DB.QueryRowContext(ctx, "SELECT "+ruleCols+" FROM notification_rules WHERE managed=? ORDER BY id LIMIT 1", kind))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return r, err
}
