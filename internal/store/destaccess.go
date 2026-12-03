package store

// Acessos dos storages de rede (0.0.39): as credenciais de cada usuário do equipamento, cifradas.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type DestAccess struct {
	ID        int64     `json:"id"`
	AccountID int64     `json:"cloud_account_id"`
	Label     string    `json:"label"`
	Summary   string    `json:"summary"` // usuário (ou UID/GID), sem segredos
	CreatedAt time.Time `json:"created_at"`
	Jobs      int       `json:"jobs"`

	Config string `json:"-"` // credenciais cifradas
}

const accessCols = "a.id, a.cloud_account_id, a.label, a.summary, a.created_at, a.config, (SELECT COUNT(*) FROM jobs j WHERE j.dest_access_id=a.id) + (SELECT COUNT(*) FROM job_copies c WHERE c.dest_access_id=a.id)"

func scanAccess(r interface{ Scan(...any) error }) (*DestAccess, error) {
	var a DestAccess
	if err := r.Scan(&a.ID, &a.AccountID, &a.Label, &a.Summary, &a.CreatedAt, &a.Config, &a.Jobs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &a, nil
}

// execer é o que *sql.DB e *sql.Tx têm em comum (a conversão dos storages antigos roda numa transação).
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func createAccess(ctx context.Context, x execer, accountID int64, label, summary, sealed string) (int64, error) {
	res, err := x.ExecContext(ctx, "INSERT INTO dest_accesses (cloud_account_id, label, summary, config) VALUES (?,?,?,?)", accountID, label, summary, sealed)
	if err != nil {
		if isDup(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) CreateAccess(ctx context.Context, accountID int64, label, summary, sealed string) (int64, error) {
	return createAccess(ctx, s.DB, accountID, label, summary, sealed)
}

func (s *Store) GetAccess(ctx context.Context, id int64) (*DestAccess, error) {
	return scanAccess(s.DB.QueryRowContext(ctx, "SELECT "+accessCols+" FROM dest_accesses a WHERE a.id=?", id))
}

// ListAccesses devolve os acessos de um storage (accountID > 0) ou de todos (0), em ordem de rótulo.
func (s *Store) ListAccesses(ctx context.Context, accountID int64) ([]DestAccess, error) {
	q, args := "SELECT "+accessCols+" FROM dest_accesses a ORDER BY a.cloud_account_id, a.label", []any{}
	if accountID > 0 {
		q, args = "SELECT "+accessCols+" FROM dest_accesses a WHERE a.cloud_account_id=? ORDER BY a.label", []any{accountID}
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DestAccess{}
	for rows.Next() {
		a, err := scanAccess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAccess(ctx context.Context, id int64, label, summary, sealed string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE dest_accesses SET label=?, summary=?, config=? WHERE id=?", label, summary, sealed, id)
	if isDup(err) {
		return ErrDuplicate
	}
	return err
}

func (s *Store) DeleteAccess(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM dest_accesses WHERE id=?", id)
	return err
}

// SetCloudConfig troca a configuração (cifrada) de um storage e o resumo mostrado na lista.
func (s *Store) SetCloudConfig(ctx context.Context, id int64, sealed, label string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE cloud_accounts SET config=?, account_label=?, dest_layout=1 WHERE id=?", sealed, label, id)
	return err
}

// LegacyDest é um storage de rede ainda no formato antigo (tudo junto numa configuração só).
type LegacyDest struct {
	ID     int64
	Name   string
	Type   string
	Config string // cifrada
}

// LegacyDestinations lista os storages de rede (fora a pasta local) ainda não convertidos para equipamento + acessos.
func (s *Store) LegacyDestinations(ctx context.Context, types []string) ([]LegacyDest, error) {
	if len(types) == 0 {
		return nil, nil
	}
	q := "SELECT id, name, type, config FROM cloud_accounts WHERE dest_layout=0 AND type IN (?" + repeatPH(len(types)-1) + ") ORDER BY id"
	args := make([]any, len(types))
	for i, t := range types {
		args[i] = t
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LegacyDest
	for rows.Next() {
		var d LegacyDest
		if err := rows.Scan(&d.ID, &d.Name, &d.Type, &d.Config); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func repeatPH(n int) string {
	b := make([]byte, 0, 2*n)
	for range n {
		b = append(b, ",?"...)
	}
	return string(b)
}

// ConvertedAccess é um acesso criado na conversão de um grupo de storages antigos.
type ConvertedAccess struct {
	Label, Summary, Sealed string
}

// ConvertedJob diz para onde vão os jobs de um storage antigo: o acesso (índice em Accesses) e o local.
type ConvertedJob struct {
	OldID       int64
	AccessIndex int
	Share, Base string
}

// ConvertDestGroup grava, numa transação, a conversão de um grupo de storages antigos do mesmo equipamento: o primeiro
// (keepID) vira o equipamento, ganha os acessos, recebe os jobs de todos e os outros são apagados.
func (s *Store) ConvertDestGroup(ctx context.Context, keepID int64, sealedEquip, label string, accesses []ConvertedAccess, jobs []ConvertedJob) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "UPDATE cloud_accounts SET config=?, account_label=?, dest_layout=1 WHERE id=?", sealedEquip, label, keepID); err != nil {
		return err
	}
	ids := make([]int64, len(accesses))
	for i, a := range accesses {
		if ids[i], err = createAccess(ctx, tx, keepID, a.Label, a.Summary, a.Sealed); err != nil {
			return err
		}
	}
	for _, j := range jobs {
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET cloud_account_id=?, dest_access_id=?, dest_share=?, dest_base=?, version=version+1 WHERE cloud_account_id=? AND dest_access_id IS NULL",
			keepID, ids[j.AccessIndex], j.Share, j.Base, j.OldID); err != nil {
			return err
		}
		if j.OldID != keepID {
			if _, err := tx.ExecContext(ctx, "DELETE FROM cloud_accounts WHERE id=?", j.OldID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
