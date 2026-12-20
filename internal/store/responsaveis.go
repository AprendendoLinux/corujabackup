package store

// Responsáveis e avisos por job (0.0.85).
//
//   - job_recipients: quem recebe o aviso de cada execução de um job, cada um com os próprios eventos (failed, warning, ok).
//   - agent_notify: os responsáveis por um agente (aviso de offline e de "voltou"; o agente nos resumos deles).
//   - router_notify: os responsáveis por um roteador MikroTik com backup individual (o roteador nos resumos deles).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

// JobEvents são os eventos do aviso de cada execução.
var JobEvents = []string{"failed", "warning", "ok"}

// JobRecipient é um destinatário do aviso de cada execução de um job.
type JobRecipient struct {
	JobID     int64    `json:"job_id,omitempty"`
	ChannelID int64    `json:"channel_id"`
	Events    []string `json:"events"`
}

// JobAlerts é o aviso de cada execução de um job: quem recebe e os anexos do e-mail.
type JobAlerts struct {
	Recipients []JobRecipient `json:"recipients"`
	AttachPDF  bool           `json:"attach_pdf"`
	AttachLogs bool           `json:"attach_logs"`
}

// NormEvents deixa os eventos na ordem fixa, sem repetidos e só os válidos de "valid".
func NormEvents(ev, valid []string) []string {
	out := []string{}
	for _, v := range valid {
		if slices.Contains(ev, v) {
			out = append(out, v)
		}
	}
	return out
}

// GetJobAlerts devolve o aviso de cada execução de um job (sem linha em job_notify: os anexos ligados).
func (s *Store) GetJobAlerts(ctx context.Context, jobID int64) (JobAlerts, error) {
	a := JobAlerts{Recipients: []JobRecipient{}, AttachPDF: true, AttachLogs: true}
	err := s.DB.QueryRowContext(ctx, "SELECT attach_pdf, attach_logs FROM job_notify WHERE job_id=?", jobID).Scan(&a.AttachPDF, &a.AttachLogs)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return a, err
	}
	rs, err := s.jobRecipients(ctx, "WHERE job_id=?", jobID)
	a.Recipients = rs
	return a, err
}

// AllJobRecipients devolve todos os destinatários de todos os jobs.
func (s *Store) AllJobRecipients(ctx context.Context) ([]JobRecipient, error) {
	return s.jobRecipients(ctx, "")
}

func (s *Store) jobRecipients(ctx context.Context, where string, args ...any) ([]JobRecipient, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT job_id, channel_id, events FROM job_recipients "+where+" ORDER BY job_id, channel_id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobRecipient{}
	for rows.Next() {
		var r JobRecipient
		var ev string
		if err := rows.Scan(&r.JobID, &r.ChannelID, &ev); err != nil {
			return nil, err
		}
		r.Events = NormEvents(strings.Split(ev, ","), JobEvents)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetJobAlerts grava o aviso de cada execução de um job. Também espelha no formato até a 0.0.84 (job_notify.mode,
// events e channel_ids), para uma volta de versão continuar avisando quem recebe.
func (s *Store) SetJobAlerts(ctx context.Context, jobID int64, a JobAlerts) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM job_recipients WHERE job_id=?", jobID); err != nil {
		return err
	}
	var ids []int64
	var union []string
	seen := map[int64]bool{}
	for _, r := range a.Recipients {
		ev := NormEvents(r.Events, JobEvents)
		if seen[r.ChannelID] || len(ev) == 0 {
			continue
		}
		seen[r.ChannelID] = true
		if _, err := tx.ExecContext(ctx, "INSERT INTO job_recipients (job_id, channel_id, events) VALUES (?,?,?)", jobID, r.ChannelID, strings.Join(ev, ",")); err != nil {
			return err
		}
		ids = append(ids, r.ChannelID)
		union = append(union, ev...)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	mode := "custom"
	if len(ids) == 0 {
		mode, ids = "off", []int64{}
	}
	ch, _ := json.Marshal(ids)
	if _, err := tx.ExecContext(ctx, `INSERT INTO job_notify (job_id, mode, events, channel_ids, attach_pdf, attach_logs) VALUES (?,?,?,?,?,?)
  ON DUPLICATE KEY UPDATE mode=VALUES(mode), events=VALUES(events), channel_ids=VALUES(channel_ids), attach_pdf=VALUES(attach_pdf), attach_logs=VALUES(attach_logs)`,
		jobID, mode, strings.Join(NormEvents(union, JobEvents), ","), string(ch), a.AttachPDF, a.AttachLogs); err != nil {
		return err
	}
	return tx.Commit()
}

// ---------------------------------------------------------------- responsáveis por roteador

// AllRouterNotify devolve os responsáveis por cada roteador (job MikroTik individual).
func (s *Store) AllRouterNotify(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT job_id, channel_id FROM router_notify ORDER BY job_id, channel_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var j, c int64
		if err := rows.Scan(&j, &c); err != nil {
			return nil, err
		}
		out[j] = append(out[j], c)
	}
	return out, rows.Err()
}

// SetRouterNotify troca os responsáveis por um roteador.
func (s *Store) SetRouterNotify(ctx context.Context, jobID int64, channelIDs []int64) error {
	return s.replacePairs(ctx, "router_notify", "job_id", jobID, "channel_id", channelIDs)
}

// SetChannelRouters troca os roteadores de que um destinatário é responsável.
func (s *Store) SetChannelRouters(ctx context.Context, channelID int64, jobIDs []int64) error {
	return s.replacePairs(ctx, "router_notify", "channel_id", channelID, "job_id", jobIDs)
}

// SetChannelAgents troca os agentes de que um destinatário é responsável.
func (s *Store) SetChannelAgents(ctx context.Context, channelID int64, agentIDs []int64) error {
	return s.replacePairs(ctx, "agent_notify", "channel_id", channelID, "agent_id", agentIDs)
}

// replacePairs troca as linhas (by=id, other=cada um de ids) de uma tabela de vínculos.
func (s *Store) replacePairs(ctx context.Context, table, by string, id int64, other string, ids []int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+by+"=?", id); err != nil {
		return err
	}
	seen := map[int64]bool{}
	for _, x := range ids {
		if seen[x] || x <= 0 {
			continue
		}
		seen[x] = true
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+" ("+by+", "+other+") VALUES (?,?)", id, x); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Responsibilities devolve, de cada destinatário, os agentes e os roteadores de que é responsável.
func (s *Store) Responsibilities(ctx context.Context) (agents, routers map[int64][]int64, err error) {
	agents, routers = map[int64][]int64{}, map[int64][]int64{}
	links, err := s.AllAgentLinks(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, l := range links {
		agents[l.ChannelID] = append(agents[l.ChannelID], l.AgentID)
	}
	rn, err := s.AllRouterNotify(ctx)
	if err != nil {
		return nil, nil, err
	}
	for j, chans := range rn {
		for _, c := range chans {
			routers[c] = append(routers[c], j)
		}
	}
	for _, m := range []map[int64][]int64{agents, routers} {
		for k := range m {
			slices.Sort(m[k])
		}
	}
	return agents, routers, nil
}

// SentRef é um aviso já enviado de verdade: o destinatário e a referência.
type SentRef struct {
	ChannelID int64
	Ref       string
}

// SentSince devolve os avisos de um tipo enviados de verdade (sem os "sem envio") por uma regra desde "since".
func (s *Store) SentSince(ctx context.Context, ruleID int64, kind string, since time.Time) ([]SentRef, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT channel_id, ref FROM notifications WHERE rule_id=? AND kind=? AND status='sent'
  AND subject NOT LIKE 'sem envio%' AND channel_id IS NOT NULL AND created_at >= ? ORDER BY id`, ruleID, kind, since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SentRef
	for rows.Next() {
		var r SentRef
		if err := rows.Scan(&r.ChannelID, &r.Ref); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddAgentOwner torna um destinatário responsável por um agente (sem mexer no que já existe).
func (s *Store) AddAgentOwner(ctx context.Context, agentID, channelID int64) error {
	_, err := s.DB.ExecContext(ctx, "INSERT IGNORE INTO agent_notify (agent_id, channel_id) VALUES (?,?)", agentID, channelID)
	return err
}

// AddRouterOwner torna um destinatário responsável por um roteador (job MikroTik individual).
func (s *Store) AddRouterOwner(ctx context.Context, jobID, channelID int64) error {
	_, err := s.DB.ExecContext(ctx, "INSERT IGNORE INTO router_notify (job_id, channel_id) VALUES (?,?)", jobID, channelID)
	return err
}
