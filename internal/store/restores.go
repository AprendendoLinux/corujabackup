package store

// Restaurações com registro próprio (0.0.65): cada pedido (arquivos, bancos, extração no agente, MikroTik no
// equipamento, downloads) vira uma linha em restores, com o andamento e o log. O agente informa pelo uid da ação.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Tipos de restauração.
const (
	RestoreFiles    = "files"    // itens escolhidos de um backup de arquivos
	RestoreDatabase = "database" // bancos (no banco do job, em outro, num contêiner novo ou só os dumps)
	RestoreExtract  = "extract"  // backup inteiro extraído no agente
	RestoreDownload = "download" // baixado pelo navegador
	RestoreMikrotik = "mikrotik" // configuração aplicada num roteador
)

type Restore struct {
	ID              int64      `json:"id"`
	UID             string     `json:"uid"`
	Kind            string     `json:"kind"`
	RunID           int64      `json:"run_id"`
	JobID           int64      `json:"job_id"`
	JobName         string     `json:"job_name"`
	JobKind         string     `json:"job_kind"`
	BackupName      string     `json:"backup_name"`
	BackupAt        *time.Time `json:"backup_at"`
	SourceAgentID   int64      `json:"source_agent_id"`
	SourceAgentName string     `json:"source_agent_name"`
	AgentID         int64      `json:"agent_id"`
	AgentName       string     `json:"agent_name"`
	UserID          int64      `json:"-"`
	Username        string     `json:"username"`
	What            string     `json:"what"`
	Destination     string     `json:"destination"`
	Status          string     `json:"status"`
	Phase           string     `json:"phase"`
	ProgressPct     int        `json:"progress_pct"`
	Progress        *Progress  `json:"progress,omitempty"`
	Bytes           int64      `json:"bytes"`
	Items           int64      `json:"items"`
	Error           string     `json:"error"`
	CancelRequested bool       `json:"cancel_requested"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

// RestoreUpdate é o que o agente (ou o Server, nos downloads) informa sobre uma restauração.
type RestoreUpdate struct {
	State    string // running | ok | failed | canceled
	Message  string
	Lines    []RunLog
	Phase    string
	Pct      int
	Progress *Progress
	Bytes    int64 // 0 = não mudou
	Items    int64
}

const restoreSelect = `SELECT id, uid, kind, COALESCE(run_id,0), COALESCE(job_id,0), job_name, job_kind, backup_name, backup_at,
  source_agent_id, source_agent_name, agent_id, agent_name, user_id, username, what, destination, status, phase, progress_pct,
  progress, bytes, items, COALESCE(error,''), cancel_requested_at IS NOT NULL, started_at, finished_at, created_at FROM restores `

func scanRestore(sc interface{ Scan(...any) error }) (Restore, error) {
	var x Restore
	var prog string
	var bAt, st, fin sql.NullTime
	err := sc.Scan(&x.ID, &x.UID, &x.Kind, &x.RunID, &x.JobID, &x.JobName, &x.JobKind, &x.BackupName, &bAt, &x.SourceAgentID,
		&x.SourceAgentName, &x.AgentID, &x.AgentName, &x.UserID, &x.Username, &x.What, &x.Destination, &x.Status, &x.Phase,
		&x.ProgressPct, &prog, &x.Bytes, &x.Items, &x.Error, &x.CancelRequested, &st, &fin, &x.CreatedAt)
	if err != nil {
		return x, err
	}
	if bAt.Valid {
		x.BackupAt = &bAt.Time
	}
	if st.Valid {
		x.StartedAt = &st.Time
	}
	if fin.Valid {
		x.FinishedAt = &fin.Time
	}
	if prog != "" && (x.Status == "running" || x.Status == "queued") {
		var p Progress
		if json.Unmarshal([]byte(prog), &p) == nil {
			x.Progress = &p
		}
	}
	return x, nil
}

func clipS(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && s[len(s)-1]&0xC0 == 0x80 { // não corta um caractere UTF-8 ao meio
		s = s[:len(s)-1]
	}
	if len(s) > 0 && s[len(s)-1]&0xC0 == 0xC0 {
		s = s[:len(s)-1]
	}
	return s
}

// CreateRestore registra um pedido de restauração (estado "queued"); x.UID vem preenchido de quem pede.
func (s *Store) CreateRestore(ctx context.Context, x *Restore) error {
	var runID, jobID any
	if x.RunID != 0 {
		runID = x.RunID
	}
	if x.JobID != 0 {
		jobID = x.JobID
	}
	st := x.Status
	if st == "" {
		st = "queued"
	}
	var started any
	if st == "running" {
		started = time.Now().UTC()
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO restores (uid, kind, run_id, job_id, job_name, job_kind, backup_name, backup_at,
  source_agent_id, source_agent_name, agent_id, agent_name, user_id, username, what, destination, status, started_at, updated_at)
  VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`, x.UID, x.Kind, runID, jobID, clipS(x.JobName, 255), x.JobKind,
		clipS(x.BackupName, 255), x.BackupAt, x.SourceAgentID, clipS(x.SourceAgentName, 100), x.AgentID, clipS(x.AgentName, 100),
		x.UserID, clipS(x.Username, 100), clipS(x.What, 1000), clipS(x.Destination, 1000), st, started)
	if err != nil {
		return err
	}
	x.ID, _ = res.LastInsertId()
	x.Status = st
	return nil
}

// RestoreByID devolve uma restauração.
func (s *Store) RestoreByID(ctx context.Context, id int64) (Restore, error) {
	x, err := scanRestore(s.DB.QueryRowContext(ctx, restoreSelect+"WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, err
}

// RestoreByUID devolve uma restauração pelo uid da ação.
func (s *Store) RestoreByUID(ctx context.Context, uid string) (Restore, error) {
	x, err := scanRestore(s.DB.QueryRowContext(ctx, restoreSelect+"WHERE uid=?", uid))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, err
}

// DeleteRestore desfaz o registro de um pedido que nem chegou ao agente (agente offline, recusa imediata).
func (s *Store) DeleteRestore(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM restores WHERE id=? AND status='queued'", id)
	return err
}

// OpenRestoreUID acha a restauração em aberto de uma execução, de um agente e de um tipo (agentes que não devolvem o uid
// da ação no log); "" se não houver.
func (s *Store) OpenRestoreUID(ctx context.Context, runUID string, agentID int64, kind string) string {
	var uid string
	_ = s.DB.QueryRowContext(ctx, `SELECT x.uid FROM restores x JOIN runs r ON r.id=x.run_id
  WHERE r.uid=? AND x.agent_id=? AND x.kind=? AND x.status IN ('queued','running') ORDER BY x.id DESC LIMIT 1`, runUID, agentID, kind).Scan(&uid)
	return uid
}

// ApplyRestore grava o andamento informado (só do agente que executa; agentID 0 = o próprio Server).
func (s *Store) ApplyRestore(ctx context.Context, agentID int64, uid string, u RestoreUpdate) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, agent int64
	var status string
	err = tx.QueryRowContext(ctx, "SELECT id, agent_id, status FROM restores WHERE uid=? FOR UPDATE", uid).Scan(&id, &agent, &status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && agentID != 0 && agent != agentID) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := addRestoreLines(ctx, tx, id, u.Lines); err != nil {
		return err
	}
	if status != "queued" && status != "running" { // já terminou: só o log tardio entra
		return tx.Commit()
	}
	switch u.State {
	case "ok", "failed", "canceled":
		var errText any
		if u.State != "ok" && u.Message != "" {
			errText = clipS(u.Message, 4000)
		}
		_, err = tx.ExecContext(ctx, `UPDATE restores SET status=?, error=?, phase='', progress='', progress_pct=IF(?='ok',100,progress_pct),
  bytes=IF(?>0,?,bytes), items=IF(?>0,?,items), started_at=COALESCE(started_at, UTC_TIMESTAMP(3)), finished_at=UTC_TIMESTAMP(3),
  updated_at=UTC_TIMESTAMP(3) WHERE id=?`, u.State, errText, u.State, u.Bytes, u.Bytes, u.Items, u.Items, id)
	default:
		prog := ""
		if u.Progress != nil {
			if b, e := json.Marshal(u.Progress); e == nil && len(b) <= 1000 {
				prog = string(b)
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE restores SET status='running', phase=?, progress_pct=?, progress=?, bytes=IF(?>0,?,bytes),
  items=IF(?>0,?,items), started_at=COALESCE(started_at, UTC_TIMESTAMP(3)), updated_at=UTC_TIMESTAMP(3) WHERE id=?`,
			clipS(u.Phase, 20), u.Pct, prog, u.Bytes, u.Bytes, u.Items, u.Items, id)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func addRestoreLines(ctx context.Context, tx *sql.Tx, id int64, lines []RunLog) error {
	if len(lines) == 0 {
		return nil
	}
	var next int
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM restore_logs WHERE restore_id=?", id).Scan(&next); err != nil {
		return err
	}
	for _, l := range lines {
		next++
		lv := l.Level
		if lv != "warn" && lv != "error" {
			lv = "info"
		}
		at := l.At
		if at.IsZero() {
			at = time.Now()
		}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO restore_logs (restore_id, seq, at, level, text) VALUES (?,?,?,?,?)", id, next, at.UTC(), lv, clipS(l.Text, 1000)); err != nil {
			return err
		}
	}
	return nil
}

// AddRestoreLog acrescenta linhas ao log (do Server: pedido, download).
func (s *Store) AddRestoreLog(ctx context.Context, id int64, lines ...RunLog) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT id FROM restores WHERE id=? FOR UPDATE", id); err != nil {
		return err
	}
	if err := addRestoreLines(ctx, tx, id, lines); err != nil {
		return err
	}
	return tx.Commit()
}

// RestoreLogsAfter devolve o log com seq maior que after.
func (s *Store) RestoreLogsAfter(ctx context.Context, id int64, after, limit int) ([]RunLog, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT seq, at, level, text FROM restore_logs WHERE restore_id=? AND seq>? ORDER BY seq LIMIT ?", id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunLog{}
	for rows.Next() {
		var l RunLog
		if err := rows.Scan(&l.Seq, &l.At, &l.Level, &l.Text); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// RestoreFilter filtra a lista de restaurações.
type RestoreFilter struct {
	AgentID  int64   // o servidor de origem OU o que restaurou
	JobIDs   []int64 // vazio = todos
	RunID    int64
	Status   string
	From, To time.Time
	Limit    int
	// Scope: só as restaurações de backups dos agentes do escopo (equipes, 0.0.87); o zero vale tudo
	Scope *Scope
}

// ListRestores lista as restaurações, das mais recentes para as mais antigas.
func (s *Store) ListRestores(ctx context.Context, f RestoreFilter) ([]Restore, error) {
	var where []string
	var args []any
	if f.Scope != nil && !f.Scope.All {
		ids := f.Scope.AgentIDs()
		if len(ids) == 0 {
			return []Restore{}, nil
		}
		in, a := inList(ids)
		where, args = append(where, "source_agent_id IN ("+in+")"), append(args, a...)
	}
	if f.AgentID != 0 {
		where, args = append(where, "(source_agent_id=? OR agent_id=?)"), append(args, f.AgentID, f.AgentID)
	}
	if len(f.JobIDs) > 0 {
		where = append(where, "job_id IN (?"+strings.Repeat(",?", len(f.JobIDs)-1)+")")
		for _, id := range f.JobIDs {
			args = append(args, id)
		}
	}
	if f.RunID != 0 {
		where, args = append(where, "run_id=?"), append(args, f.RunID)
	}
	if f.Status != "" {
		where, args = append(where, "status=?"), append(args, f.Status)
	}
	if !f.From.IsZero() {
		where, args = append(where, "created_at>=?"), append(args, f.From.UTC())
	}
	if !f.To.IsZero() {
		where, args = append(where, "created_at<?"), append(args, f.To.UTC())
	}
	q := restoreSelect
	if len(where) > 0 {
		q += "WHERE " + strings.Join(where, " AND ") + " "
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	q += "ORDER BY id DESC LIMIT ?"
	args = append(args, f.Limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Restore{}
	for rows.Next() {
		x, err := scanRestore(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// RestoreCounts conta as restaurações de cada execução (para "Restaurado N vezes" no detalhe do backup).
func (s *Store) RestoreCount(ctx context.Context, runID int64) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM restores WHERE run_id=?", runID).Scan(&n)
	return n
}

// RequestRestoreCancel marca o pedido de cancelamento (segue "running" até o agente confirmar).
func (s *Store) RequestRestoreCancel(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE restores SET cancel_requested_at=COALESCE(cancel_requested_at, UTC_TIMESTAMP(3)) WHERE id=? AND status IN ('queued','running')", id)
	return err
}

// FailStaleRestores dá como perdidas as restaurações sem notícia do agente desde before (agente reiniciado, canal caído).
func (s *Store) FailStaleRestores(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE restores SET status=IF(cancel_requested_at IS NULL,'failed','canceled'),
  error=IF(cancel_requested_at IS NULL,'sem notícias do agente: ele foi reiniciado ou perdeu a conexão durante a restauração','cancelado pelo usuário'),
  phase='', progress='', finished_at=UTC_TIMESTAMP(3) WHERE status IN ('queued','running') AND updated_at < ?`, before.UTC())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RunningRestores lista as restaurações em andamento (para o Painel).
func (s *Store) RunningRestores(ctx context.Context) ([]Restore, error) {
	rows, err := s.DB.QueryContext(ctx, restoreSelect+"WHERE status IN ('queued','running') ORDER BY id DESC LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Restore{}
	for rows.Next() {
		x, err := scanRestore(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// RunSizes devolve o tamanho (bytes_output) de cada arquivo de backup do job, pelo nome (para o andamento das restaurações).
func (s *Store) RunSizes(ctx context.Context, jobID int64, names []string) map[string]int64 {
	out := map[string]int64{}
	if len(names) == 0 {
		return out
	}
	args := []any{jobID}
	for _, n := range names {
		args = append(args, n)
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT output_name, MAX(bytes_output) FROM runs WHERE job_id=? AND output_name IN (?"+strings.Repeat(",?", len(names)-1)+") GROUP BY output_name", args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		var b int64
		if rows.Scan(&n, &b) == nil {
			out[n] = b
		}
	}
	return out
}
