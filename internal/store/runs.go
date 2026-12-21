package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AprendendoLinux/corujabackup/internal/diagnose"
	"slices"
	"strings"
	"time"
)

type Run struct {
	ID           int64      `json:"id"`
	UID          string     `json:"uid"`
	JobID        int64      `json:"job_id"`
	JobName      string     `json:"job_name"`
	AgentID      int64      `json:"agent_id"`
	AgentName    string     `json:"agent_name"`
	Trigger      string     `json:"trigger"`
	ScheduledFor *time.Time `json:"scheduled_for"`
	Status       string     `json:"status"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
	BytesSource  int64      `json:"bytes_source"`
	BytesOutput  int64      `json:"bytes_output"`
	Files        int64      `json:"files"`
	SHA256       string     `json:"sha256"`
	OutputName   string     `json:"output_name"`
	Error        string     `json:"error"`
	CreatedAt    time.Time  `json:"created_at"`

	Phase       string `json:"phase"`
	ProgressPct int    `json:"progress_pct"`
	// Progress: o andamento detalhado enquanto roda (0.0.60); nil quando o agente não informa (agentes antigos) ou terminou
	Progress        *Progress `json:"progress,omitempty"`
	CloudStatus     string    `json:"cloud_status"`
	CloudPath       string    `json:"cloud_path"`
	CloudHash       string    `json:"cloud_hash"`
	CloudVerifiedBy string    `json:"cloud_verified_by"`
	BackupKind      string    `json:"backup_kind"` // full | incremental
	// DestName: o storage em que o backup ficou ("nas-cpd › /volume1/backups"), como era quando a execução terminou
	DestName string `json:"dest_name"`
	// CancelRequested: alguém pediu para cancelar e o agente ainda está interrompendo (só faz sentido enquanto roda)
	CancelRequested bool `json:"cancel_requested"`
	// GroupUID: execução de uma etapa, parte da execução do job principal com esse uid
	GroupUID string `json:"group_uid,omitempty"`
	// CopiesTotal e CopiesOK: as cópias em outros storages desta execução e quantas foram conferidas (0.0.47)
	CopiesTotal int `json:"copies_total"`
	CopiesOK    int `json:"copies_ok"`
	// Hint: o que provavelmente aconteceu e o que fazer, a partir do erro (0.0.60; vazio quando não há dica)
	Hint string `json:"hint,omitempty"`
	// StepsStorage: num job com várias etapas, onde as etapas guardaram o backup (0.0.80). A execução do principal não
	// envia nada sozinha; sem isto, o Histórico dizia "só no agente" mesmo com todas as etapas no storage.
	StepsStorage *StepsStorage `json:"steps_storage,omitempty"`
}

// StepsStorage resume o storage das etapas de uma execução com várias etapas (0.0.80).
type StepsStorage struct {
	Steps       int      `json:"steps"`        // etapas da execução
	WithStorage int      `json:"with_storage"` // etapas que enviam a um storage
	OK          int      `json:"ok"`           // enviadas e conferidas
	Failed      int      `json:"failed"`       // envio falhou
	Dests       []string `json:"dests"`        // storages usados (sem repetir)
	CopiesTotal int      `json:"copies_total"`
	CopiesOK    int      `json:"copies_ok"`
}

// FillStepsStorage preenche StepsStorage nas execuções de jobs com várias etapas (as que têm etapas), numa consulta só.
func (s *Store) FillStepsStorage(ctx context.Context, runs []Run) error {
	idx := map[string][]int{}
	var args []any
	for i, r := range runs {
		if r.GroupUID == "" && r.UID != "" {
			if _, ok := idx[r.UID]; !ok {
				args = append(args, r.UID)
			}
			idx[r.UID] = append(idx[r.UID], i)
		}
	}
	if len(args) == 0 {
		return nil
	}
	q := `SELECT r.group_uid, r.cloud_status, r.dest_name,
  (SELECT COUNT(*) FROM run_copies rc WHERE rc.run_id=r.id), (SELECT COUNT(*) FROM run_copies rc WHERE rc.run_id=r.id AND rc.status='ok')
  FROM runs r WHERE r.group_uid IN (?` + strings.Repeat(",?", len(args)-1) + `) ORDER BY r.id`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	sum := map[string]*StepsStorage{}
	for rows.Next() {
		var uid, cs, dest string
		var ct, co int
		if err := rows.Scan(&uid, &cs, &dest, &ct, &co); err != nil {
			return err
		}
		x := sum[uid]
		if x == nil {
			x = &StepsStorage{Dests: []string{}}
			sum[uid] = x
		}
		x.Steps++
		x.CopiesTotal += ct
		x.CopiesOK += co
		switch cs {
		case "ok":
			x.WithStorage++
			x.OK++
		case "failed":
			x.WithStorage++
			x.Failed++
		}
		if dest != "" && (cs == "ok" || cs == "failed") && !slices.Contains(x.Dests, dest) {
			x.Dests = append(x.Dests, dest)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for uid, x := range sum {
		for _, i := range idx[uid] {
			runs[i].StepsStorage = x
		}
	}
	return nil
}

// Progress é o andamento detalhado de uma execução em curso (0.0.60). Total 0 = total ainda desconhecido; Unit diz o que
// Done/Total/Rate contam ("bytes" ou "items"); ETA em segundos (0 = sem estimativa); Step/Steps só nos jobs com etapas.
type Progress struct {
	Done   int64  `json:"done"`
	Total  int64  `json:"total"`
	Unit   string `json:"unit,omitempty"`
	Detail string `json:"detail,omitempty"`
	Rate   int64  `json:"rate,omitempty"`
	ETA    int64  `json:"eta,omitempty"`
	Step   int    `json:"step,omitempty"`
	Steps  int    `json:"steps,omitempty"`
}

type RunLog struct {
	Seq   int       `json:"seq"`
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
}

const runSelect = `SELECT r.id, r.uid, r.job_id, j.name, r.agent_id, a.name, r.trigger_kind, r.scheduled_for, r.status, r.started_at, r.finished_at,
  r.bytes_source, r.bytes_output, r.files, r.sha256, r.output_name, COALESCE(r.error,''), r.created_at,
  r.phase, r.progress_pct, r.progress, r.cloud_status, r.cloud_path, r.cloud_hash, r.cloud_verified_by, r.backup_kind, r.cancel_requested_at IS NOT NULL, COALESCE(r.group_uid,''), r.dest_name,
  (SELECT COUNT(*) FROM run_copies rc WHERE rc.run_id=r.id), (SELECT COUNT(*) FROM run_copies rc WHERE rc.run_id=r.id AND rc.status='ok')
  FROM runs r JOIN jobs j ON j.id=r.job_id JOIN agents a ON a.id=r.agent_id `

func scanRun(r interface{ Scan(...any) error }) (*Run, error) {
	var x Run
	var sf, st, fi sql.NullTime
	var prog string
	if err := r.Scan(&x.ID, &x.UID, &x.JobID, &x.JobName, &x.AgentID, &x.AgentName, &x.Trigger, &sf, &x.Status, &st, &fi,
		&x.BytesSource, &x.BytesOutput, &x.Files, &x.SHA256, &x.OutputName, &x.Error, &x.CreatedAt,
		&x.Phase, &x.ProgressPct, &prog, &x.CloudStatus, &x.CloudPath, &x.CloudHash, &x.CloudVerifiedBy, &x.BackupKind, &x.CancelRequested, &x.GroupUID, &x.DestName, &x.CopiesTotal, &x.CopiesOK); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if sf.Valid {
		x.ScheduledFor = &sf.Time
	}
	if x.Error != "" && x.Status != "ok" {
		x.Hint = diagnose.Hint(x.Error)
	}
	if prog != "" && (x.Status == "running" || x.Status == "queued") {
		var p Progress
		if json.Unmarshal([]byte(prog), &p) == nil {
			x.Progress = &p
		}
	}
	if st.Valid {
		x.StartedAt = &st.Time
	}
	if fi.Valid {
		x.FinishedAt = &fi.Time
	}
	return &x, nil
}

func IsFinal(status string) bool {
	switch status {
	case "ok", "warning", "failed", "canceled", "missed", "skipped":
		return true
	}
	return false
}

// CreateQueuedRun registra uma execução manual pedida pela interface (o agente a assume pelo run_uid).
func (s *Store) CreateQueuedRun(ctx context.Context, uid string, jobID, agentID int64) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO runs (uid, job_id, agent_id, trigger_kind, status) VALUES (?,?,?, 'manual', 'queued')", uid, jobID, agentID)
	return err
}

type Report struct {
	UID          string
	JobID        int64
	AgentID      int64
	Trigger      string
	ScheduledFor time.Time // zero = nenhum
	Final        bool
	Started      bool
	Status       string
	StartedAt    time.Time
	FinishedAt   time.Time
	BytesSource  int64
	BytesOutput  int64
	Files        int64
	SHA256       string
	OutputName   string
	Error        string
	Logs         []RunLog

	Phase           string
	ProgressPct     int
	Progress        *Progress // andamento detalhado (0.0.60)
	CloudStatus     string
	CloudPath       string
	CloudHash       string
	CloudVerifiedBy string
	BackupKind      string
	GroupUID        string    // etapa de um job com várias etapas: uid da execução do principal
	Copies          []RunCopy // final: o resultado de cada cópia em outro storage (0.0.47)
}

// ApplyReport grava (de forma idempotente) o que o agente informou. Nunca tira uma execução do estado final.
// ApplyReport grava o relatório e ignora o detalhe de término (veja ApplyReportX).
func (s *Store) ApplyReport(ctx context.Context, r Report) error {
	_, _, err := s.ApplyReportX(ctx, r)
	return err
}

// ApplyReportX grava o relatório e informa se esta chamada fez a execução terminar (e qual é o id dela), para disparar notificações.
func (s *Store) ApplyReportX(ctx context.Context, r Report) (finished bool, runID int64, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	var jobAgent int64
	if err := tx.QueryRowContext(ctx, "SELECT agent_id FROM jobs WHERE id=?", r.JobID).Scan(&jobAgent); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, 0, ErrNotFound
		}
		return false, 0, err
	}
	if jobAgent != r.AgentID {
		return false, 0, ErrNotFound // um agente só relata jobs que são dele
	}
	var id int64
	var cur string
	var curErr sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT id, status, error FROM runs WHERE uid=? FOR UPDATE", r.UID).Scan(&id, &cur, &curErr)
	if errors.Is(err, sql.ErrNoRows) {
		var sched any
		if !r.ScheduledFor.IsZero() {
			sched = r.ScheduledFor.UTC()
			// adota uma linha "missed" do mesmo horário (o agente recuperou o atraso)
			var mid int64
			e := tx.QueryRowContext(ctx, "SELECT id FROM runs WHERE job_id=? AND scheduled_for=? AND status='missed' FOR UPDATE", r.JobID, r.ScheduledFor.UTC()).Scan(&mid)
			if e == nil {
				if _, err := tx.ExecContext(ctx, "UPDATE runs SET uid=?, status='running', error=NULL WHERE id=?", r.UID, mid); err != nil {
					return false, 0, err
				}
				id, cur = mid, "running"
			}
		}
		if id == 0 {
			trig := r.Trigger
			if trig != "manual" {
				trig = "schedule"
			}
			res, err := tx.ExecContext(ctx, "INSERT INTO runs (uid, job_id, agent_id, trigger_kind, scheduled_for, status, group_uid) VALUES (?,?,?,?,?, 'queued', ?)", r.UID, r.JobID, r.AgentID, trig, sched, nullStr(r.GroupUID))
			if err != nil {
				if isDup(err) { // outra execução do mesmo horário já existe: ignora o duplicado
					return false, 0, nil
				}
				return false, 0, err
			}
			id, _ = res.LastInsertId()
			cur = "queued"
		}
	} else if err != nil {
		return false, 0, err
	}
	// dada como perdida numa queda do canal, mas o agente seguiu e mandou o resultado: vale o resultado real
	lost := cur == "failed" && curErr.String == LostRunError
	if lost && !r.Final {
		return false, id, tx.Commit() // andamento atrasado não reabre a execução; só o resultado final
	}
	if IsFinal(cur) && cur != "missed" && !lost {
		return false, id, tx.Commit() // já finalizada: relatórios repetidos não alteram nada
	}
	if r.Started && !r.StartedAt.IsZero() {
		if _, err := tx.ExecContext(ctx, "UPDATE runs SET status='running', started_at=? WHERE id=? AND status IN ('queued','running','missed')", r.StartedAt.UTC(), id); err != nil {
			return false, 0, err
		}
	}
	if r.Final {
		if r.GroupUID == "" && r.Status != "failed" && r.Status != "canceled" && r.Status != "skipped" {
			// job com etapas: uma etapa com falha (inclusive a que o Server deu como perdida) é falha do job, sempre
			if failed, err := failedSteps(ctx, tx, r.UID); err != nil {
				return false, 0, err
			} else if len(failed) > 0 {
				msg := fmt.Sprintf("%d etapa(s) com falha — %s", len(failed), strings.Join(failed, " ‖ "))
				if r.Error != "" {
					msg += " ‖ " + r.Error
				}
				r.Status, r.Error = "failed", msg
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET status=?, started_at=COALESCE(started_at, ?), finished_at=?, bytes_source=?, bytes_output=?, files=?, sha256=?, output_name=?, error=? WHERE id=?`,
			r.Status, nullTime(r.StartedAt), nullTime(r.FinishedAt), r.BytesSource, r.BytesOutput, r.Files, r.SHA256, r.OutputName, nullStr(r.Error), id); err != nil {
			return false, 0, err
		}
		kind := r.BackupKind
		if kind != "incremental" {
			kind = "full"
		}
		if _, err := tx.ExecContext(ctx, "UPDATE runs SET phase='', progress='', progress_pct=?, cloud_status=?, cloud_path=?, cloud_hash=?, cloud_verified_by=?, backup_kind=? WHERE id=?",
			r.ProgressPct, cloudStatusOrNone(r.CloudStatus), r.CloudPath, r.CloudHash, r.CloudVerifiedBy, kind, id); err != nil {
			return false, 0, err
		}
		if err := setDestName(ctx, tx, id); err != nil {
			return false, 0, err
		}
		if err := saveRunCopies(ctx, tx, id, r.JobID, r.Copies); err != nil {
			return false, 0, err
		}
	} else {
		if r.BytesSource > 0 || r.Files > 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE runs SET bytes_source=?, bytes_output=?, files=? WHERE id=?", r.BytesSource, r.BytesOutput, r.Files, id); err != nil {
				return false, 0, err
			}
		}
		// o tipo e o nome aparecem desde o início (agentes 0.0.77+); o resultado final os confirma
		if r.BackupKind == "full" || r.BackupKind == "incremental" {
			if _, err := tx.ExecContext(ctx, "UPDATE runs SET backup_kind=? WHERE id=? AND status IN ('queued','running')", r.BackupKind, id); err != nil {
				return false, 0, err
			}
		}
		if r.OutputName != "" {
			if _, err := tx.ExecContext(ctx, "UPDATE runs SET output_name=? WHERE id=? AND status IN ('queued','running')", r.OutputName, id); err != nil {
				return false, 0, err
			}
		}
		if r.Phase != "" {
			prog := ""
			if r.Progress != nil {
				if b, err := json.Marshal(r.Progress); err == nil && len(b) <= 1000 {
					prog = string(b)
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE runs SET phase=?, progress_pct=?, progress=? WHERE id=? AND status IN ('queued','running')", r.Phase, r.ProgressPct, prog, id); err != nil {
				return false, 0, err
			}
		}
	}
	for _, l := range r.Logs {
		txt := l.Text
		if len(txt) > 1000 {
			txt = txt[:1000]
		}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO run_logs (run_id, seq, at, level, text) VALUES (?,?,?,?,?)", id, l.Seq, l.At.UTC(), l.Level, txt); err != nil {
			return false, 0, err
		}
	}
	return r.Final, id, tx.Commit()
}

// LostRunError é o motivo gravado quando o Server dá uma execução como perdida (o agente reconectou sem ela).
// Se o resultado real chegar depois, ele substitui essa falha.
const LostRunError = "o agente foi reiniciado ou perdeu a execução durante o backup"

// failedSteps lista as etapas com falha de um job principal, já gravadas ("rótulo: motivo").
func failedSteps(ctx context.Context, tx *sql.Tx, parentUID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(NULLIF(j.step_label,''), j.name), COALESCE(r.error,'')
	  FROM runs r JOIN jobs j ON j.id=r.job_id WHERE r.group_uid=? AND r.status='failed' ORDER BY r.id`, parentUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var label, e string
		if err := rows.Scan(&label, &e); err != nil {
			return nil, err
		}
		if e == "" {
			e = "falhou"
		}
		out = append(out, label+": "+e)
	}
	return out, rows.Err()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// MarkMissed registra um horário previsto que o agente não cumpriu (ignora se já existir execução desse horário).
func (s *Store) MarkMissed(ctx context.Context, uid string, jobID, agentID int64, scheduledFor time.Time, reason string) (int64, error) {
	res, err := s.DB.ExecContext(ctx, "INSERT IGNORE INTO runs (uid, job_id, agent_id, trigger_kind, scheduled_for, status, error) VALUES (?,?,?, 'schedule', ?, 'missed', ?)",
		uid, jobID, agentID, scheduledFor.UTC(), reason)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, nil // já existia uma execução desse horário
	}
	return res.LastInsertId()
}

func (s *Store) HasRunAt(ctx context.Context, jobID int64, scheduledFor time.Time) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM runs WHERE job_id=? AND scheduled_for=?", jobID, scheduledFor.UTC()).Scan(&n)
	return n > 0, err
}

func (s *Store) GetRun(ctx context.Context, id int64) (*Run, error) {
	return scanRun(s.DB.QueryRowContext(ctx, runSelect+"WHERE r.id=?", id))
}

func (s *Store) RunByUID(ctx context.Context, uid string) (*Run, error) {
	return scanRun(s.DB.QueryRowContext(ctx, runSelect+"WHERE r.uid=?", uid))
}

// RunByOutput devolve a execução de um job que gerou o arquivo name (a mais recente, se houver mais de uma).
func (s *Store) RunByOutput(ctx context.Context, jobID int64, name string) (*Run, error) {
	return scanRun(s.DB.QueryRowContext(ctx, runSelect+"WHERE r.job_id=? AND r.output_name=? ORDER BY r.id DESC LIMIT 1", jobID, name))
}

func (s *Store) RunLogs(ctx context.Context, runID int64) ([]RunLog, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT seq, at, level, text FROM run_logs WHERE run_id=? ORDER BY seq", runID)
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

// ListRuns lista as execuções mais recentes (filtros opcionais: job e status).
func (s *Store) ListRuns(ctx context.Context, jobID int64, status string, limit int) ([]Run, error) {
	return s.ListRunsBetween(ctx, jobID, status, time.Time{}, time.Time{}, limit)
}

// ListRunsBetween é ListRuns com um intervalo [from, to) opcional (zero = sem limite), pelo horário de início (ou o
// agendado, nas perdidas).
func (s *Store) ListRunsBetween(ctx context.Context, jobID int64, status string, from, to time.Time, limit int) ([]Run, error) {
	return s.ListRunsOf(ctx, 0, jobID, status, from, to, limit)
}

// ListRunsOf é ListRunsBetween só das execuções de um servidor (agentID 0 = todos; 0.0.65, filtro do Histórico).
func (s *Store) ListRunsOf(ctx context.Context, agentID, jobID int64, status string, from, to time.Time, limit int) ([]Run, error) {
	return s.ListRunsIn(ctx, ScopeAll, agentID, jobID, status, from, to, limit)
}

// ListRunsIn é o ListRunsOf restrito aos agentes do escopo (equipes, 0.0.87).
func (s *Store) ListRunsIn(ctx context.Context, sc Scope, agentID, jobID int64, status string, from, to time.Time, limit int) ([]Run, error) {
	q, args := runSelect+"WHERE 1=1", []any{}
	if !sc.All {
		ids := sc.AgentIDs()
		if len(ids) == 0 {
			return []Run{}, nil
		}
		in, a := inList(ids)
		q += " AND r.agent_id IN (" + in + ")"
		args = append(args, a...)
	}
	if agentID > 0 {
		q += " AND r.agent_id=?"
		args = append(args, agentID)
	}
	if !from.IsZero() {
		q += " AND COALESCE(r.started_at, r.scheduled_for, r.created_at) >= ?"
		args = append(args, from.UTC())
	}
	if !to.IsZero() {
		q += " AND COALESCE(r.started_at, r.scheduled_for, r.created_at) < ?"
		args = append(args, to.UTC())
	}
	if jobID > 0 {
		q += " AND r.job_id=?"
		args = append(args, jobID)
	} else {
		q += " AND r.group_uid IS NULL" // as etapas aparecem dentro da execução do job principal
	}
	if status != "" {
		q += " AND r.status=?"
		args = append(args, status)
	}
	q += " ORDER BY COALESCE(r.started_at, r.scheduled_for, r.created_at) DESC, r.id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		x, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// LastRuns devolve a execução mais recente de cada job.
func (s *Store) LastRuns(ctx context.Context) (map[int64]Run, error) {
	return s.lastRuns(ctx, "")
}

// LastRealRuns é a última execução de cada job que de fato rodou ou deveria ter rodado: as puladas (a anterior ainda
// rodava) ficam de fora (0.0.79). É a que o resumo mostra como "última" do job.
func (s *Store) LastRealRuns(ctx context.Context) (map[int64]Run, error) {
	return s.lastRuns(ctx, " AND status<>'skipped'")
}

func (s *Store) lastRuns(ctx context.Context, cond string) (map[int64]Run, error) {
	rows, err := s.DB.QueryContext(ctx, runSelect+"WHERE r.id = (SELECT MAX(id) FROM runs WHERE job_id=r.job_id"+cond+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Run{}
	for rows.Next() {
		x, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out[x.JobID] = *x
	}
	return out, rows.Err()
}

type RunStats struct {
	OK, Warning, Failed, Missed, Running int
}

func (s *Store) StatsSince(ctx context.Context, since time.Time) (RunStats, error) {
	return s.StatsSinceIn(ctx, ScopeAll, since)
}

// StatsSinceIn é o StatsSince restrito aos agentes do escopo (equipes, 0.0.87).
func (s *Store) StatsSinceIn(ctx context.Context, sc Scope, since time.Time) (RunStats, error) {
	var st RunStats
	q, args := "SELECT status, COUNT(*) FROM runs WHERE created_at >= ? AND group_uid IS NULL", []any{since.UTC()}
	if !sc.All {
		ids := sc.AgentIDs()
		if len(ids) == 0 {
			return st, nil
		}
		in, a := inList(ids)
		q += " AND agent_id IN (" + in + ")"
		args = append(args, a...)
	}
	rows, err := s.DB.QueryContext(ctx, q+" GROUP BY status", args...)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return st, err
		}
		switch k {
		case "ok":
			st.OK = n
		case "warning":
			st.Warning = n
		case "failed":
			st.Failed = n
		case "missed":
			st.Missed = n
		case "running", "queued":
			st.Running += n
		}
	}
	return st, rows.Err()
}

func (s *Store) PurgeRuns(ctx context.Context, olderThan time.Time) error {
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM restores WHERE created_at < ? AND status NOT IN ('queued','running')", olderThan.UTC()); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, "DELETE FROM runs WHERE created_at < ? AND status NOT IN ('queued','running')", olderThan.UTC())
	return err
}

// DeleteQueuedRun desfaz o registro de uma execução manual que não chegou a ser entregue ao agente.
func (s *Store) DeleteQueuedRun(ctx context.Context, uid string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM runs WHERE uid=? AND status='queued'", uid)
	return err
}

func cloudStatusOrNone(s string) string {
	switch s {
	case "ok", "failed":
		return s
	}
	return "none"
}

// FailStaleRuns dá como falhas as execuções que o Server acha que estão rodando num agente que acabou de se
// (re)conectar mas que o agente não lista como ativas (ele foi reiniciado no meio do backup).
func (s *Store) FailStaleRuns(ctx context.Context, agentID int64, activeUIDs []string) (int64, error) {
	q := "UPDATE runs SET status='failed', phase='', finished_at=UTC_TIMESTAMP(3), error=? WHERE agent_id=? AND status IN ('queued','running') AND created_at < ?"
	args := []any{LostRunError, agentID, time.Now().UTC().Add(-90 * time.Second)}
	if len(activeUIDs) > 0 {
		in := "(?" + strings.Repeat(",?", len(activeUIDs)-1) + ")"
		// a etapa de um job principal que segue ativo também segue viva: os agentes até a 0.0.61 não listavam a etapa
		// em andamento no Hello, e uma simples reconexão a marcava como perdida
		q += " AND uid NOT IN " + in + " AND (group_uid IS NULL OR group_uid NOT IN " + in + ")"
		for range 2 {
			for _, u := range activeUIDs {
				args = append(args, u)
			}
		}
	}
	res, err := s.DB.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RunLogsAfter devolve as linhas do log com seq maior que after (para a transmissão ao vivo).
func (s *Store) RunLogsAfter(ctx context.Context, runID int64, after int, limit int) ([]RunLog, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT seq, at, level, text FROM run_logs WHERE run_id=? AND seq>? ORDER BY seq LIMIT ?", runID, after, limit)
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

type ActionResult struct {
	RunUID          string
	Kind            string
	State           string // running | ok | failed
	Message         string
	Lines           []RunLog // sem seq: é atribuído aqui (a partir de 10000)
	CloudStatus     string
	CloudPath       string
	CloudHash       string
	CloudVerifiedBy string
	CopyID          int64 // reenvio a uma cópia em outro storage (0.0.47)
}

const actionSeqBase = 10000

// ApplyActionLog grava o andamento de uma ação posterior (reenvio à nuvem, extração) no log da execução e, quando um reenvio
// termina bem, atualiza os dados de nuvem da execução (e corrige o estado se a única falha era o envio).
func (s *Store) ApplyActionLog(ctx context.Context, agentID int64, a ActionResult) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, runAgent, jobID int64
	var status, errText, cloudStatus string
	err = tx.QueryRowContext(ctx, "SELECT id, agent_id, job_id, status, COALESCE(error,''), cloud_status FROM runs WHERE uid=? FOR UPDATE", a.RunUID).Scan(&id, &runAgent, &jobID, &status, &errText, &cloudStatus)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && runAgent != agentID) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var next int
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq), ?) FROM run_logs WHERE run_id=? AND seq>=?", actionSeqBase-1, id, actionSeqBase).Scan(&next); err != nil {
		return err
	}
	for _, l := range a.Lines {
		next++
		txt := l.Text
		if len(txt) > 1000 {
			txt = txt[:1000]
		}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO run_logs (run_id, seq, at, level, text) VALUES (?,?,?,?,?)", id, next, l.At.UTC(), l.Level, txt); err != nil {
			return err
		}
	}
	if a.Kind == "reupload" && a.State == "ok" && a.CopyID != 0 { // cópia em outro storage
		if err := saveRunCopies(ctx, tx, id, jobID, []RunCopy{{CopyID: a.CopyID, Status: "ok", Path: a.CloudPath, Hash: a.CloudHash, VerifiedBy: a.CloudVerifiedBy}}); err != nil {
			return err
		}
		// o único aviso era a cópia que falhou: com todas conferidas, a execução fica como sucesso
		var bad int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM run_copies WHERE run_id=? AND status<>'ok'", id).Scan(&bad); err != nil {
			return err
		}
		if bad == 0 && status == "warning" && cloudStatus == "ok" && strings.HasPrefix(errText, CopyWarnPrefix) {
			if _, err := tx.ExecContext(ctx, "UPDATE runs SET status='ok', error=NULL WHERE id=?", id); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if a.Kind == "reupload" && a.State == "ok" {
		if _, err := tx.ExecContext(ctx, "UPDATE runs SET cloud_status='ok', cloud_path=?, cloud_hash=?, cloud_verified_by=? WHERE id=?", a.CloudPath, a.CloudHash, a.CloudVerifiedBy, id); err != nil {
			return err
		}
		if err := setDestName(ctx, tx, id); err != nil {
			return err
		}
		if status == "failed" && (strings.Contains(errText, "envio para a nuvem falhou") || strings.Contains(errText, "envio para o storage falhou")) {
			if _, err := tx.ExecContext(ctx, "UPDATE runs SET status='ok', error=NULL WHERE id=?", id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// setDestName guarda na execução o storage do job (nome e compartilhamento), quando ela foi enviada a um storage.
// O que já foi gravado não muda: a foto é do momento em que o backup foi para lá.
func setDestName(ctx context.Context, tx *sql.Tx, runID int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs r JOIN jobs j ON j.id = r.job_id JOIN cloud_accounts c ON c.id = j.cloud_account_id
  SET r.dest_name = LEFT(CONCAT(c.name, IF(j.dest_share <> '', CONCAT(' › ', j.dest_share), '')), 255)
  WHERE r.id = ? AND r.cloud_status <> 'none' AND r.dest_name = ''`, runID)
	return err
}

// RequestCancel marca que o cancelamento foi pedido (a execução segue "running" até o agente confirmar).
func (s *Store) RequestCancel(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE runs SET cancel_requested_at=COALESCE(cancel_requested_at, UTC_TIMESTAMP(3)) WHERE id=? AND status IN ('queued','running')", id)
	return err
}

// RunsOfGroup devolve as execuções das etapas de uma execução de job com várias etapas, na ordem das etapas.
func (s *Store) RunsOfGroup(ctx context.Context, groupUID string) ([]Run, error) {
	rows, err := s.DB.QueryContext(ctx, runSelect+"WHERE r.group_uid=? ORDER BY j.step_pos, r.id", groupUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		x, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}
