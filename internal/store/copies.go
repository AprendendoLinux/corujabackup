package store

// Vários storages por job (0.0.47): além do storage principal, o job pode mandar o mesmo arquivo a outros storages.
// Uma cópia tem os mesmos campos de storage do job (conta, pasta, retenção, acesso e local de rede); Job.WithCopy monta
// um job "virtual" com o storage da cópia, e assim o envio, a conferência, a retenção e a leitura usam o mesmo código
// do storage principal. Jobs com várias etapas guardam as cópias no principal; as etapas as herdam, e cada cópia pode
// valer só para algumas etapas (Steps, 0.0.58).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// CopyWarnPrefix abre o erro de uma execução cujo único aviso é uma cópia que falhou (igual ao do agente).
const CopyWarnPrefix = "o backup está no storage principal, mas falhou a cópia em "

// MaxCopies é o limite de cópias além do storage principal.
const MaxCopies = 3

type JobCopy struct {
	ID             int64  `json:"id"`
	JobID          int64  `json:"job_id"`
	Pos            int    `json:"pos"`
	CloudAccountID int64  `json:"cloud_account_id"`
	CloudFolder    string `json:"cloud_folder"`
	CloudKeep      int    `json:"cloud_keep"`
	CloudKeepDays  int    `json:"cloud_keep_days"`
	DestAccessID   *int64 `json:"dest_access_id"`
	DestShare      string `json:"dest_share"`
	DestBase       string `json:"dest_base"`
	// Steps: num job com várias etapas, os ids das etapas que vão para esta cópia (vazio = todas, inclusive as novas).
	Steps []int64 `json:"steps"`
}

// ForStep diz se a cópia vale para a etapa stepID.
func (c JobCopy) ForStep(stepID int64) bool {
	return len(c.Steps) == 0 || slices.Contains(c.Steps, stepID)
}

func stepsJSON(ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// WithCopy devolve o job com o storage da cópia no lugar do principal (sem gravação direta: a cópia sai do arquivo do
// agente).
func (j Job) WithCopy(c JobCopy) Job {
	acc := c.CloudAccountID
	j.CloudAccountID = &acc
	j.CloudFolder, j.CloudKeep, j.CloudKeepDays, j.CloudDirect = c.CloudFolder, c.CloudKeep, c.CloudKeepDays, false
	j.DestAccessID, j.DestShare, j.DestBase = nil, c.DestShare, c.DestBase
	if c.DestAccessID != nil {
		v := *c.DestAccessID
		j.DestAccessID = &v
	}
	return j
}

const copyCols = "id, job_id, pos, cloud_account_id, cloud_folder, cloud_keep, cloud_keep_days, dest_access_id, dest_share, dest_base, steps"

func scanCopy(r interface{ Scan(...any) error }) (JobCopy, error) {
	var c JobCopy
	var acc sql.NullInt64
	var steps string
	err := r.Scan(&c.ID, &c.JobID, &c.Pos, &c.CloudAccountID, &c.CloudFolder, &c.CloudKeep, &c.CloudKeepDays, &acc, &c.DestShare, &c.DestBase, &steps)
	if steps != "" {
		_ = json.Unmarshal([]byte(steps), &c.Steps)
	}
	if acc.Valid {
		v := acc.Int64
		c.DestAccessID = &v
	}
	return c, err
}

// JobCopies lista as cópias gravadas no job (na ordem).
func (s *Store) JobCopies(ctx context.Context, jobID int64) ([]JobCopy, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+copyCols+" FROM job_copies WHERE job_id=? ORDER BY pos, id", jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobCopy{}
	for rows.Next() {
		c, err := scanCopy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AllJobCopies devolve as cópias de todos os jobs, por job.
func (s *Store) AllJobCopies(ctx context.Context) (map[int64][]JobCopy, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+copyCols+" FROM job_copies ORDER BY job_id, pos, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]JobCopy{}
	for rows.Next() {
		c, err := scanCopy(rows)
		if err != nil {
			return nil, err
		}
		out[c.JobID] = append(out[c.JobID], c)
	}
	return out, rows.Err()
}

// CopiesOf devolve as cópias que valem para o job: as dele ou, numa etapa, as do job principal que valem para ela.
func (s *Store) CopiesOf(ctx context.Context, j *Job) ([]JobCopy, error) {
	if j.ParentID != nil {
		all, err := s.JobCopies(ctx, *j.ParentID)
		if err != nil {
			return nil, err
		}
		out := []JobCopy{}
		for _, c := range all {
			if c.ForStep(j.ID) {
				out = append(out, c)
			}
		}
		return out, nil
	}
	return s.JobCopies(ctx, j.ID)
}

// CopyOf devolve a cópia id se ela valer para o job (dele ou do principal da etapa).
func (s *Store) CopyOf(ctx context.Context, j *Job, id int64) (*JobCopy, error) {
	owner := j.ID
	if j.ParentID != nil {
		owner = *j.ParentID
	}
	c, err := scanCopy(s.DB.QueryRowContext(ctx, "SELECT "+copyCols+" FROM job_copies WHERE id=? AND job_id=?", id, owner))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ReplaceJobCopies grava as cópias do job: atualiza as que têm id (do próprio job), cria as novas e apaga as que saíram.
// Os ids ficam estáveis (o histórico de cada cópia continua ligado a ela). Chamado junto com CreateJob/UpdateJob.
func (s *Store) ReplaceJobCopies(ctx context.Context, jobID int64, list []JobCopy) error {
	if len(list) > MaxCopies {
		return fmt.Errorf("no máximo %d cópias por job", MaxCopies)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keep := []any{jobID}
	q := "DELETE FROM job_copies WHERE job_id=?"
	for i, c := range list {
		acc := sql.NullInt64{}
		if c.DestAccessID != nil {
			acc = sql.NullInt64{Int64: *c.DestAccessID, Valid: true}
		}
		if c.ID != 0 {
			res, err := tx.ExecContext(ctx, `UPDATE job_copies SET pos=?, cloud_account_id=?, cloud_folder=?, cloud_keep=?, cloud_keep_days=?, dest_access_id=?, dest_share=?, dest_base=?, steps=?
  WHERE id=? AND job_id=?`, i, c.CloudAccountID, c.CloudFolder, c.CloudKeep, c.CloudKeepDays, acc, c.DestShare, c.DestBase, stepsJSON(c.Steps), c.ID, jobID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				var exists int
				if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM job_copies WHERE id=? AND job_id=?", c.ID, jobID).Scan(&exists); err != nil {
					return err
				}
				if exists == 0 {
					return ErrNotFound
				}
			}
		} else {
			res, err := tx.ExecContext(ctx, `INSERT INTO job_copies (job_id, pos, cloud_account_id, cloud_folder, cloud_keep, cloud_keep_days, dest_access_id, dest_share, dest_base, steps)
  VALUES (?,?,?,?,?,?,?,?,?,?)`, jobID, i, c.CloudAccountID, c.CloudFolder, c.CloudKeep, c.CloudKeepDays, acc, c.DestShare, c.DestBase, stepsJSON(c.Steps))
			if err != nil {
				return err
			}
			c.ID, _ = res.LastInsertId()
		}
		keep = append(keep, c.ID)
		if i == 0 {
			q += " AND id NOT IN (?"
		} else {
			q += ",?"
		}
	}
	if len(list) > 0 {
		q += ")"
	}
	if _, err := tx.ExecContext(ctx, q, keep...); err != nil {
		return err
	}
	return tx.Commit() // a versão do job sobe no UpdateJob da mesma gravação (e a agenda vai de novo ao agente)
}

// RunCopy é o resultado de uma cópia numa execução.
type RunCopy struct {
	CopyID     int64  `json:"copy_id"`
	AccountID  int64  `json:"cloud_account_id"`
	Label      string `json:"label"`
	Status     string `json:"status"` // ok | failed | skipped
	Path       string `json:"path"`
	Hash       string `json:"hash"`
	VerifiedBy string `json:"verified_by"`
	Error      string `json:"error"`
	Net        bool   `json:"net"` // storage de rede ou S3 (o Server não baixa pelo navegador); preenchido na API
}

func saveRunCopies(ctx context.Context, tx *sql.Tx, runID, jobID int64, list []RunCopy) error {
	for _, c := range list {
		// o storage fica guardado no resultado: a leitura de um backup antigo usa o storage em que ele foi gravado
		var acc int64
		var name, share string
		err := tx.QueryRowContext(ctx, `SELECT c.cloud_account_id, a.name, c.dest_share FROM job_copies c JOIN cloud_accounts a ON a.id=c.cloud_account_id
  WHERE c.id=? AND c.job_id IN (SELECT COALESCE(parent_id, id) FROM jobs WHERE id=?)`, c.CopyID, jobID).Scan(&acc, &name, &share)
		if errors.Is(err, sql.ErrNoRows) {
			continue // a cópia foi removida do job enquanto o backup rodava
		}
		if err != nil {
			return err
		}
		label := name
		if share != "" {
			label += " › " + share
		}
		if c.Label != "" && label == "" {
			label = c.Label
		}
		if len([]rune(label)) > 200 {
			label = string([]rune(label)[:200])
		}
		status := c.Status
		switch status {
		case "ok", "failed", "skipped":
		default:
			status = "failed"
		}
		errText := c.Error
		if len(errText) > 2000 {
			errText = errText[:2000]
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO run_copies (run_id, copy_id, cloud_account_id, label, status, path, hash, verified_by, error) VALUES (?,?,?,?,?,?,?,?,?)
  ON DUPLICATE KEY UPDATE cloud_account_id=VALUES(cloud_account_id), label=VALUES(label), status=VALUES(status), path=VALUES(path), hash=VALUES(hash), verified_by=VALUES(verified_by), error=VALUES(error)`,
			runID, c.CopyID, acc, label, status, clipStr(c.Path, 1024), clipStr(c.Hash, 255), clipStr(c.VerifiedBy, 40), nullStr(errText)); err != nil {
			return err
		}
	}
	return nil
}

func clipStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// RunCopies lista o resultado das cópias de uma execução.
func (s *Store) RunCopies(ctx context.Context, runID int64) ([]RunCopy, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT copy_id, cloud_account_id, label, status, path, hash, verified_by, COALESCE(error,'') FROM run_copies WHERE run_id=? ORDER BY copy_id", runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunCopy{}
	for rows.Next() {
		var c RunCopy
		if err := rows.Scan(&c.CopyID, &c.AccountID, &c.Label, &c.Status, &c.Path, &c.Hash, &c.VerifiedBy, &c.Error); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RunCopyByOutput devolve o resultado da cópia copyID do arquivo name do job (a execução mais recente que o gerou).
func (s *Store) RunCopyByOutput(ctx context.Context, jobID, copyID int64, name string) (*RunCopy, error) {
	var c RunCopy
	err := s.DB.QueryRowContext(ctx, `SELECT rc.copy_id, rc.cloud_account_id, rc.label, rc.status, rc.path, rc.hash, rc.verified_by, COALESCE(rc.error,'')
  FROM run_copies rc JOIN runs r ON r.id=rc.run_id WHERE r.job_id=? AND r.output_name=? AND rc.copy_id=? ORDER BY r.id DESC LIMIT 1`, jobID, name, copyID).
		Scan(&c.CopyID, &c.AccountID, &c.Label, &c.Status, &c.Path, &c.Hash, &c.VerifiedBy, &c.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}
