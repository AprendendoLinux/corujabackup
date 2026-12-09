package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Problem é um problema encontrado nos backups (0.0.61): um job que falhou, terminou com aviso ou perdeu o horário, ou
// um agente fora do ar. Fica aberto até o job voltar a dar certo (ou o agente voltar) e guarda como foi resolvido.
type Problem struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"` // job | agent
	JobID     int64     `json:"job_id,omitempty"`
	AgentID   int64     `json:"agent_id,omitempty"`
	JobName   string    `json:"job_name,omitempty"`
	AgentName string    `json:"agent_name"`
	Severity  string    `json:"severity"` // failed | warning | missed | offline
	Status    string    `json:"status"`   // open | resolved
	FirstSeen time.Time `json:"first_seen_at"`
	LastSeen  time.Time `json:"last_seen_at"`
	Count     int       `json:"occurrences"`
	FirstRun  int64     `json:"first_run_id,omitempty"`
	LastRun   int64     `json:"last_run_id,omitempty"`
	FirstErr  string    `json:"first_error,omitempty"`
	LastErr   string    `json:"last_error,omitempty"`
	// Hint: o que fazer, a partir do último erro (preenchido pela API)
	Hint string `json:"hint,omitempty"`

	AgentVersionOpen  string `json:"agent_version_open,omitempty"`
	ServerVersionOpen string `json:"server_version_open,omitempty"`

	ResolvedAt            *time.Time `json:"resolved_at,omitempty"`
	ResolvedHow           string     `json:"resolved_how,omitempty"` // run_ok | agent_back | job_deleted | agent_deleted | manual
	ResolvedRun           int64      `json:"resolved_run_id,omitempty"`
	AgentVersionResolved  string     `json:"agent_version_resolved,omitempty"`
	ServerVersionResolved string     `json:"server_version_resolved,omitempty"`
	JobChangedAt          *time.Time `json:"job_changed_at,omitempty"`

	Note   string     `json:"note,omitempty"`
	NoteBy string     `json:"note_by,omitempty"`
	NoteAt *time.Time `json:"note_at,omitempty"`
}

const problemCols = `id, kind, COALESCE(job_id,0), COALESCE(agent_id,0), job_name, agent_name, severity, status, first_seen_at, last_seen_at,
  occurrences, COALESCE(first_run_id,0), COALESCE(last_run_id,0), COALESCE(first_error,''), COALESCE(last_error,''), agent_version_open,
  server_version_open, resolved_at, resolved_how, COALESCE(resolved_run_id,0), agent_version_resolved, server_version_resolved,
  job_changed_at, COALESCE(note,''), note_by, note_at`

func scanProblem(r interface{ Scan(...any) error }) (*Problem, error) {
	var p Problem
	var res, changed, noteAt sql.NullTime
	err := r.Scan(&p.ID, &p.Kind, &p.JobID, &p.AgentID, &p.JobName, &p.AgentName, &p.Severity, &p.Status, &p.FirstSeen, &p.LastSeen,
		&p.Count, &p.FirstRun, &p.LastRun, &p.FirstErr, &p.LastErr, &p.AgentVersionOpen, &p.ServerVersionOpen, &res, &p.ResolvedHow,
		&p.ResolvedRun, &p.AgentVersionResolved, &p.ServerVersionResolved, &changed, &p.Note, &p.NoteBy, &noteAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.ResolvedAt, p.JobChangedAt, p.NoteAt = nt(res), nt(changed), nt(noteAt)
	return &p, nil
}

func nt(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// ListProblems devolve os problemas (status "open", "resolved" ou "" para todos), os mais recentes primeiro, e quantos
// estão abertos.
func (s *Store) ListProblems(ctx context.Context, status string, limit int) ([]Problem, int, error) {
	q := "SELECT " + problemCols + " FROM problems"
	var args []any
	if status != "" {
		q += " WHERE status=?"
		args = append(args, status)
	}
	// abertos: o mais recente primeiro; resolvidos: o resolvido por último primeiro
	q += " ORDER BY status='open' DESC, COALESCE(resolved_at, last_seen_at) DESC, id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Problem{}
	for rows.Next() {
		p, err := scanProblem(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var open int
	err = s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM problems WHERE status='open'").Scan(&open)
	return out, open, err
}

func (s *Store) GetProblem(ctx context.Context, id int64) (*Problem, error) {
	return scanProblem(s.DB.QueryRowContext(ctx, "SELECT "+problemCols+" FROM problems WHERE id=?", id))
}

// SetProblemNote grava a nota da equipe; resolve=true também fecha o problema à mão (se estiver aberto).
func (s *Store) SetProblemNote(ctx context.Context, id int64, note, by string, resolve bool, serverVersion string) error {
	res, err := s.DB.ExecContext(ctx, "UPDATE problems SET note=?, note_by=?, note_at=NOW() WHERE id=?", nullStr(note), by, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetProblem(ctx, id); err != nil {
			return err
		}
	}
	if resolve {
		_, err = s.DB.ExecContext(ctx, `UPDATE problems p LEFT JOIN agents a ON a.id=p.agent_id SET p.status='resolved', p.resolved_at=NOW(),
		  p.resolved_how='manual', p.agent_version_resolved=COALESCE(a.agent_version,''), p.server_version_resolved=? WHERE p.id=? AND p.status='open'`,
			serverVersion, id)
	}
	return err
}

// PendingProblemRun é uma execução terminada que o rastreador de problemas ainda não analisou.
type PendingProblemRun struct {
	ID        int64
	JobID     int64
	AgentID   int64
	JobName   string
	AgentName string
	Status    string
	Error     string
	At        time.Time
}

// PendingProblemRuns devolve, em ordem de término, as execuções terminadas ainda não analisadas (sem as etapas: elas
// contam dentro da execução do job principal).
func (s *Store) PendingProblemRuns(ctx context.Context, limit int) ([]PendingProblemRun, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.job_id, r.agent_id, j.name, COALESCE(a.name,''), r.status, COALESCE(r.error,''),
	  COALESCE(r.finished_at, r.scheduled_for, r.created_at) AS t
	  FROM runs r JOIN jobs j ON j.id=r.job_id LEFT JOIN agents a ON a.id=r.agent_id
	  WHERE r.problem_checked=0 AND r.status IN ('ok','warning','failed','missed','canceled') AND r.group_uid IS NULL
	  ORDER BY t, r.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingProblemRun
	for rows.Next() {
		var p PendingProblemRun
		if err := rows.Scan(&p.ID, &p.JobID, &p.AgentID, &p.JobName, &p.AgentName, &p.Status, &p.Error, &p.At); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TrackRun aplica uma execução terminada aos problemas do job, numa transação: falha, aviso ou horário perdido abre
// (ou atualiza) o problema aberto do job; sucesso resolve. A execução fica marcada como analisada.
func (s *Store) TrackRun(ctx context.Context, r PendingProblemRun, serverVersion string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var openID int64
	var firstSeen time.Time
	err = tx.QueryRowContext(ctx, "SELECT id, first_seen_at FROM problems WHERE kind='job' AND job_id=? AND status='open' ORDER BY id DESC LIMIT 1 FOR UPDATE", r.JobID).Scan(&openID, &firstSeen)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	err = nil
	at := r.At.UTC()
	switch r.Status {
	case "failed", "warning", "missed":
		if openID == 0 {
			_, err = tx.ExecContext(ctx, `INSERT INTO problems (kind, job_id, agent_id, job_name, agent_name, severity, first_seen_at, last_seen_at,
			  first_run_id, last_run_id, first_error, last_error, agent_version_open, server_version_open)
			  SELECT 'job', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, COALESCE((SELECT agent_version FROM agents WHERE id=?),''), ?`,
				r.JobID, nullID(r.AgentID), r.JobName, r.AgentName, r.Status, at, at, r.ID, r.ID, r.Error, r.Error, r.AgentID, serverVersion)
		} else {
			// a gravidade sobe (aviso → falha) e nunca desce enquanto o problema está aberto
			_, err = tx.ExecContext(ctx, `UPDATE problems SET last_seen_at=?, last_run_id=?, last_error=?, occurrences=occurrences+1, job_name=?, agent_name=?,
			  severity=CASE WHEN severity='failed' OR ?='failed' THEN 'failed' WHEN severity='missed' OR ?='missed' THEN 'missed' ELSE 'warning' END
			  WHERE id=?`, at, r.ID, r.Error, r.JobName, r.AgentName, r.Status, r.Status, openID)
		}
	case "ok":
		if openID != 0 {
			_, err = tx.ExecContext(ctx, `UPDATE problems p LEFT JOIN agents a ON a.id=p.agent_id LEFT JOIN jobs j ON j.id=p.job_id
			  SET p.status='resolved', p.resolved_at=?, p.resolved_how='run_ok', p.resolved_run_id=?, p.agent_version_resolved=COALESCE(a.agent_version,''),
			  p.server_version_resolved=?, p.job_changed_at=IF(j.updated_at > p.first_seen_at AND j.updated_at <= ?, j.updated_at, NULL)
			  WHERE p.id=?`, at, r.ID, serverVersion, at, openID)
		}
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE runs SET problem_checked=1 WHERE id=?", r.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// TrackAgents abre um problema para cada agente sem contato há mais de "offlineAfter" e resolve os dos agentes que
// voltaram (contato nos últimos "backWithin"). Também fecha os problemas de jobs e agentes excluídos.
func (s *Store) TrackAgents(ctx context.Context, now time.Time, offlineAfter, backWithin time.Duration, serverVersion string) error {
	now = now.UTC()
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO problems (kind, agent_id, agent_name, severity, first_seen_at, last_seen_at, last_error, agent_version_open, server_version_open)
	  SELECT 'agent', a.id, a.name, 'offline', a.last_seen_at, ?, 'o agente parou de responder ao Server (sem contato por mais de 15 minutos)', a.agent_version, ?
	  FROM agents a WHERE a.revoked_at IS NULL AND a.last_seen_at IS NOT NULL AND a.last_seen_at < ?
	    AND NOT EXISTS (SELECT 1 FROM problems p WHERE p.kind='agent' AND p.agent_id=a.id AND p.status='open')`,
		now, serverVersion, now.Add(-offlineAfter)); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE problems p JOIN agents a ON a.id=p.agent_id SET p.last_seen_at=?
	  WHERE p.kind='agent' AND p.status='open' AND a.last_seen_at < ?`, now, now.Add(-backWithin)); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE problems p JOIN agents a ON a.id=p.agent_id
	  SET p.status='resolved', p.resolved_at=a.last_seen_at, p.resolved_how='agent_back', p.agent_version_resolved=a.agent_version, p.server_version_resolved=?
	  WHERE p.kind='agent' AND p.status='open' AND a.last_seen_at >= ?`, serverVersion, now.Add(-backWithin)); err != nil {
		return err
	}
	// excluídos (a chave estrangeira zerou o id) ou revogados
	if _, err := s.DB.ExecContext(ctx, `UPDATE problems SET status='resolved', resolved_at=?, resolved_how='job_deleted', server_version_resolved=?
	  WHERE kind='job' AND status='open' AND job_id IS NULL`, now, serverVersion); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE problems p LEFT JOIN agents a ON a.id=p.agent_id SET p.status='resolved', p.resolved_at=?, p.resolved_how='agent_deleted', p.server_version_resolved=?
	  WHERE p.kind='agent' AND p.status='open' AND (p.agent_id IS NULL OR a.revoked_at IS NOT NULL)`, now, serverVersion)
	return err
}

// PurgeProblems apaga os problemas resolvidos há mais tempo que o limite.
func (s *Store) PurgeProblems(ctx context.Context, olderThan time.Time) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM problems WHERE status='resolved' AND resolved_at < ?", olderThan.UTC())
	return err
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}
