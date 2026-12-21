package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// FedProvider é um provedor de login federado (OpenID Connect). Config é o JSON da configuração, com o segredo do
// cliente já cifrado; quem lê e grava é o pacote httpapi.
type FedProvider struct {
	ID        int64
	Name      string
	Kind      string
	Enabled   bool
	Config    string
	CreatedAt time.Time
}

func (s *Store) ListFedProviders(ctx context.Context) ([]FedProvider, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id, name, kind, enabled, config, created_at FROM fed_providers ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FedProvider{}
	for rows.Next() {
		var p FedProvider
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.Enabled, &p.Config, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) FedProvider(ctx context.Context, id int64) (*FedProvider, error) {
	var p FedProvider
	err := s.DB.QueryRowContext(ctx, "SELECT id, name, kind, enabled, config, created_at FROM fed_providers WHERE id=?", id).
		Scan(&p.ID, &p.Name, &p.Kind, &p.Enabled, &p.Config, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

// SaveFedProvider cria (ID 0) ou atualiza o provedor. Devolve o ID.
func (s *Store) SaveFedProvider(ctx context.Context, p FedProvider) (int64, error) {
	if p.ID == 0 {
		res, err := s.DB.ExecContext(ctx, "INSERT INTO fed_providers (name, kind, enabled, config) VALUES (?,?,?,?)", p.Name, p.Kind, p.Enabled, p.Config)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	res, err := s.DB.ExecContext(ctx, "UPDATE fed_providers SET name=?, kind=?, enabled=?, config=? WHERE id=?", p.Name, p.Kind, p.Enabled, p.Config, p.ID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.FedProvider(ctx, p.ID); err != nil {
			return 0, err
		}
	}
	return p.ID, nil
}

// DeleteFedProvider apaga o provedor e as permissões dele. Os usuários que entravam por ele ficam desativados (o
// histórico e a auditoria continuam com o nome deles) e as sessões são encerradas.
func (s *Store) DeleteFedProvider(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "DELETE FROM fed_providers WHERE id=?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE source='oidc' AND fed_provider_id=?)", id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET disabled=1 WHERE source='oidc' AND fed_provider_id=?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// FedMapping dá um perfil a quem vier do provedor num grupo, com um login/e-mail ou de um domínio de e-mail.
type FedMapping struct {
	ID         int64     `json:"id"`
	ProviderID int64     `json:"provider_id"`
	Kind       string    `json:"kind"` // group | user | domain
	Value      string    `json:"value"`
	Role       string    `json:"role"`
	CreatedAt  time.Time `json:"created_at"`
	// equipes (0.0.88): todas (AllTeams) ou só TeamIDs
	AllTeams bool    `json:"all_teams"`
	TeamIDs  []int64 `json:"team_ids"`
}

func (s *Store) ListFedMappings(ctx context.Context, providerID int64) ([]FedMapping, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, provider_id, kind, value, role, created_at, all_teams FROM fed_role_mappings
  WHERE provider_id=? ORDER BY FIELD(role,'admin','operator','viewer'), kind, value`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FedMapping{}
	for rows.Next() {
		var m FedMapping
		if err := rows.Scan(&m.ID, &m.ProviderID, &m.Kind, &m.Value, &m.Role, &m.CreatedAt, &m.AllTeams); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	teams, err := s.mappingTeams(ctx, "fed_mapping_teams")
	for i := range out {
		out[i].TeamIDs = append([]int64{}, teams[out[i].ID]...)
	}
	return out, err
}

// UpsertFedMapping grava a permissão (ou troca o perfil de uma que já existe).
func (s *Store) UpsertFedMapping(ctx context.Context, m FedMapping) (int64, error) {
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO fed_role_mappings (provider_id, kind, value, role) VALUES (?,?,?,?)
  ON DUPLICATE KEY UPDATE role=VALUES(role)`, m.ProviderID, m.Kind, m.Value, m.Role); err != nil {
		if isFK(err) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	var id int64
	err := s.DB.QueryRowContext(ctx, "SELECT id FROM fed_role_mappings WHERE provider_id=? AND kind=? AND value=?", m.ProviderID, m.Kind, m.Value).Scan(&id)
	return id, err
}

func (s *Store) SetFedMappingRole(ctx context.Context, providerID, id int64, role string) error {
	res, err := s.DB.ExecContext(ctx, "UPDATE fed_role_mappings SET role=? WHERE id=? AND provider_id=?", role, id, providerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var x int
		if errors.Is(s.DB.QueryRowContext(ctx, "SELECT 1 FROM fed_role_mappings WHERE id=? AND provider_id=?", id, providerID).Scan(&x), sql.ErrNoRows) {
			return ErrNotFound
		}
	}
	return nil
}

func (s *Store) DeleteFedMapping(ctx context.Context, providerID, id int64) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM fed_role_mappings WHERE id=? AND provider_id=?", id, providerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UserByFedSubject devolve o usuário do provedor já criado no Coruja.
func (s *Store) UserByFedSubject(ctx context.Context, providerID int64, subject string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE fed_provider_id=? AND fed_subject=?", providerID, subject))
}

// UpsertFedUser cria (no primeiro login) ou atualiza o usuário do provedor: login, nome, e-mail e perfil vêm de lá. Não
// mexe em "desativado" (um bloqueio feito no Coruja vale mesmo que o provedor libere) nem no 2FA. ErrDuplicate: o login
// já é de outro usuário (local, do AD ou de outro provedor).
func (s *Store) UpsertFedUser(ctx context.Context, providerID int64, subject, username, first, last, email, role string) (*User, error) {
	u, err := s.UserByFedSubject(ctx, providerID, subject)
	switch {
	case errors.Is(err, ErrNotFound):
		// all_teams (0.0.87): com equipes criadas, quem entra pela primeira vez começa sem nenhuma (o administrador escolhe)
		_, err = s.DB.ExecContext(ctx, `INSERT INTO users (username, display_name, first_name, last_name, email, password_hash, role, source, fed_provider_id, fed_subject, all_teams)
  VALUES (?,?,?,?,?, '', ?, 'oidc', ?, ?, (SELECT COUNT(*) = 0 FROM teams))`, username, FullName(first, last), first, last, email, role, providerID, subject)
	case err != nil:
		return nil, err
	default:
		_, err = s.DB.ExecContext(ctx, "UPDATE users SET username=?, display_name=?, first_name=?, last_name=?, email=?, role=? WHERE id=?",
			username, FullName(first, last), first, last, email, role, u.ID)
	}
	if isDup(err) {
		return nil, ErrDuplicate
	}
	if err != nil {
		return nil, err
	}
	return s.UserByFedSubject(ctx, providerID, subject)
}

// DeleteFedSessions encerra as sessões de quem entrou pelo provedor (permissões ou configuração mudaram), menos a
// sessão keep (a de quem fez a mudança; vazio = todas).
func (s *Store) DeleteFedSessions(ctx context.Context, providerID int64, keep string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE source='oidc' AND fed_provider_id=?) AND id<>?", providerID, keep)
	return err
}
