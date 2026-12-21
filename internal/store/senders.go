package store

// Remetentes (0.0.83): os servidores SMTP e os bots do Telegram, cada um com nome e a configuração cifrada. Um de cada
// tipo é o padrão.

import (
	"context"
	"database/sql"
	"errors"
)

type Sender struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"` // mail | telegram
	Name      string `json:"name"`
	Config    string `json:"-"` // cifrado
	IsDefault bool   `json:"is_default"`
	TeamID    int64  `json:"team_id"` // 0.0.90: 0 = do sistema; o padrão é um por equipe e tipo
}

const senderCols = "id, kind, name, config, is_default, team_id"

func scanSender(r interface{ Scan(...any) error }) (*Sender, error) {
	var x Sender
	if err := r.Scan(&x.ID, &x.Kind, &x.Name, &x.Config, &x.IsDefault, &x.TeamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &x, nil
}

// ListSenders devolve os remetentes de um tipo ("" = todos), o padrão primeiro.
func (s *Store) ListSenders(ctx context.Context, kind string) ([]Sender, error) {
	q, args := "SELECT "+senderCols+" FROM notify_senders", []any{}
	if kind != "" {
		q += " WHERE kind=?"
		args = append(args, kind)
	}
	rows, err := s.DB.QueryContext(ctx, q+" ORDER BY kind, is_default DESC, name", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sender{}
	for rows.Next() {
		x, err := scanSender(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

func (s *Store) GetSender(ctx context.Context, id int64) (*Sender, error) {
	return scanSender(s.DB.QueryRowContext(ctx, "SELECT "+senderCols+" FROM notify_senders WHERE id=?", id))
}

// DefaultSender devolve o remetente padrão do sistema de um tipo (ErrNotFound: nenhum). Só os do sistema (team_id 0)
// contam: o remetente de uma equipe nunca manda as mensagens do sistema nem as de outra equipe.
func (s *Store) DefaultSender(ctx context.Context, kind string) (*Sender, error) {
	return s.TeamDefaultSender(ctx, 0, kind)
}

// TeamDefaultSender devolve o remetente padrão de um tipo numa equipe (0 = o do sistema; ErrNotFound: nenhum).
func (s *Store) TeamDefaultSender(ctx context.Context, team int64, kind string) (*Sender, error) {
	return scanSender(s.DB.QueryRowContext(ctx, "SELECT "+senderCols+" FROM notify_senders WHERE kind=? AND team_id=? ORDER BY is_default DESC, id LIMIT 1", kind, team))
}

// CreateSender grava um remetente do sistema; o primeiro de um tipo vira o padrão.
func (s *Store) CreateSender(ctx context.Context, kind, name, sealed string) (int64, error) {
	return s.CreateSenderIn(ctx, 0, kind, name, sealed)
}

// CreateSenderIn grava um remetente numa equipe (0 = do sistema); o primeiro de um tipo na equipe vira o padrão dela.
func (s *Store) CreateSenderIn(ctx context.Context, team int64, kind, name, sealed string) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO notify_senders (team_id, kind, name, config, is_default)
  SELECT ?, ?, ?, ?, NOT EXISTS (SELECT 1 FROM notify_senders WHERE kind=? AND team_id=?)`, team, kind, name, sealed, kind, team)
	if err != nil {
		if isDup(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateSender(ctx context.Context, id int64, name, sealed string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE notify_senders SET name=?, config=? WHERE id=?", name, sealed, id)
	if isDup(err) {
		return ErrDuplicate
	}
	return err
}

// SetDefaultSender torna o remetente o padrão do tipo dele.
func (s *Store) SetDefaultSender(ctx context.Context, id int64) error {
	x, err := s.GetSender(ctx, id)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE notify_senders SET is_default=(id=?) WHERE kind=? AND team_id=?", id, x.Kind, x.TeamID)
	return err
}

// DeleteSender apaga o remetente; se era o padrão, o mais antigo que sobrar do mesmo tipo vira o padrão.
func (s *Store) DeleteSender(ctx context.Context, id int64) error {
	x, err := s.GetSender(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM notify_senders WHERE id=?", id); err != nil {
		return err
	}
	if x.IsDefault {
		_, err = s.DB.ExecContext(ctx, "UPDATE notify_senders SET is_default=1 WHERE kind=? AND team_id=? ORDER BY id LIMIT 1", x.Kind, x.TeamID)
	}
	return err
}
