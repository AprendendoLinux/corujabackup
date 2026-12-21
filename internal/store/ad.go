package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ADMapping associa um grupo ou usuário do AD (pelo objectGUID) a um perfil do Coruja.
type ADMapping struct {
	ID        int64     `json:"id"`
	GUID      string    `json:"guid"`
	Kind      string    `json:"kind"` // group | user
	Name      string    `json:"name"`
	DN        string    `json:"dn"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	// equipes (0.0.88): todas (AllTeams) ou só TeamIDs
	AllTeams bool    `json:"all_teams"`
	TeamIDs  []int64 `json:"team_ids"`
}

func (s *Store) ListADMappings(ctx context.Context) ([]ADMapping, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id, object_guid, kind, name, dn, role, created_at, all_teams FROM ad_role_mappings ORDER BY FIELD(role,'admin','operator','viewer'), kind, name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ADMapping{}
	for rows.Next() {
		var m ADMapping
		if err := rows.Scan(&m.ID, &m.GUID, &m.Kind, &m.Name, &m.DN, &m.Role, &m.CreatedAt, &m.AllTeams); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	teams, err := s.mappingTeams(ctx, "ad_mapping_teams")
	for i := range out {
		out[i].TeamIDs = append([]int64{}, teams[out[i].ID]...)
	}
	return out, err
}

// UpsertADMapping grava (ou troca o perfil de) a permissão do objeto.
func (s *Store) UpsertADMapping(ctx context.Context, m ADMapping) (int64, error) {
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO ad_role_mappings (object_guid, kind, name, dn, role) VALUES (?,?,?,?,?)
  ON DUPLICATE KEY UPDATE kind=VALUES(kind), name=VALUES(name), dn=VALUES(dn), role=VALUES(role)`, m.GUID, m.Kind, m.Name, m.DN, m.Role); err != nil {
		return 0, err
	}
	var id int64
	err := s.DB.QueryRowContext(ctx, "SELECT id FROM ad_role_mappings WHERE object_guid=?", m.GUID).Scan(&id)
	return id, err
}

func (s *Store) SetADMappingRole(ctx context.Context, id int64, role string) error {
	res, err := s.DB.ExecContext(ctx, "UPDATE ad_role_mappings SET role=? WHERE id=?", role, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var x int
		if errors.Is(s.DB.QueryRowContext(ctx, "SELECT 1 FROM ad_role_mappings WHERE id=?", id).Scan(&x), sql.ErrNoRows) {
			return ErrNotFound
		}
	}
	return nil
}

func (s *Store) DeleteADMapping(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM ad_role_mappings WHERE id=?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UserByADGUID devolve o usuário do AD já criado no Coruja.
func (s *Store) UserByADGUID(ctx context.Context, guid string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE ad_guid=?", guid))
}

// UpsertADUser cria (no primeiro login) ou atualiza o usuário do AD: login, nome e perfil vêm do AD. Não mexe em
// "desativado" (um bloqueio feito no Coruja vale mesmo que o AD libere) nem no 2FA.
func (s *Store) UpsertADUser(ctx context.Context, guid, username, first, last, email, role string) (*User, error) {
	u, err := s.UserByADGUID(ctx, guid)
	switch {
	case errors.Is(err, ErrNotFound):
		// all_teams (0.0.87): com equipes criadas, quem entra pela primeira vez começa sem nenhuma (o administrador escolhe)
		_, err = s.DB.ExecContext(ctx, `INSERT INTO users (username, display_name, first_name, last_name, email, password_hash, role, source, ad_guid, all_teams)
  VALUES (?,?,?,?,?, '', ?, 'ad', ?, (SELECT COUNT(*) = 0 FROM teams))`, username, FullName(first, last), first, last, email, role, guid)
		if isDup(err) {
			return nil, ErrDuplicate // já existe um usuário local com esse login
		}
		if err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		_, err = s.DB.ExecContext(ctx, "UPDATE users SET username=?, display_name=?, first_name=?, last_name=?, email=?, role=? WHERE id=?",
			username, FullName(first, last), first, last, email, role, u.ID)
		if isDup(err) {
			return nil, ErrDuplicate
		}
		if err != nil {
			return nil, err
		}
	}
	return s.UserByADGUID(ctx, guid)
}

// DeleteADSessions encerra as sessões dos usuários do AD (ao mudar as permissões ou a conexão), menos a sessão keep
// (a de quem fez a mudança, que é conferida à parte; vazio = todas).
func (s *Store) DeleteADSessions(ctx context.Context, keep string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE source='ad') AND id<>?", keep)
	return err
}
