package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Agent struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Hostname        string     `json:"hostname"`
	OS              string     `json:"os"`
	Arch            string     `json:"arch"`
	AgentVersion    string     `json:"agent_version"`
	DockerAvailable bool       `json:"docker_available"`
	IP              string     `json:"ip"`
	CredentialHash  string     `json:"-"`
	CreatedAt       time.Time  `json:"created_at"`
	LastSeenAt      *time.Time `json:"last_seen_at"`
	RevokedAt       *time.Time `json:"revoked_at"`
	Address         string     `json:"address"` // host:porta onde o Server conecta no agente
	// 0.0.70: OfflineAlert=false para servidores desligados de propósito (sem aviso de offline); PausedAt para o servidor
	// em manutenção (jobs fora da agenda e sem aviso de offline, até "Retomar")
	OfflineAlert bool       `json:"offline_alert"`
	PausedAt     *time.Time `json:"paused_at"`
	PausedBy     string     `json:"paused_by"`
	ResumedAt    *time.Time `json:"resumed_at"`
	// TeamID: a equipe do agente (0.0.87); 0 = sem equipe (só quem enxerga todas as equipes o vê)
	TeamID int64 `json:"team_id"`
}

// Paused diz se o servidor está pausado (em manutenção).
func (a *Agent) Paused() bool { return a != nil && a.PausedAt != nil }

// AlertsOffline diz se ficar offline gera aviso: não quando o servidor é desligado de propósito ou está pausado.
func (a *Agent) AlertsOffline() bool { return a != nil && a.OfflineAlert && a.PausedAt == nil }

const agentCols = "id, name, hostname, os, arch, agent_version, docker_available, ip, credential_hash, created_at, last_seen_at, revoked_at, address, offline_alert, paused_at, paused_by, resumed_at, COALESCE(team_id,0)"

func scanAgent(r interface{ Scan(...any) error }) (*Agent, error) {
	var a Agent
	var ls, rv, pa, ra sql.NullTime
	if err := r.Scan(&a.ID, &a.Name, &a.Hostname, &a.OS, &a.Arch, &a.AgentVersion, &a.DockerAvailable, &a.IP, &a.CredentialHash, &a.CreatedAt, &ls, &rv, &a.Address,
		&a.OfflineAlert, &pa, &a.PausedBy, &ra, &a.TeamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if ls.Valid {
		t := ls.Time
		a.LastSeenAt = &t
	}
	if rv.Valid {
		t := rv.Time
		a.RevokedAt = &t
	}
	if pa.Valid {
		t := pa.Time
		a.PausedAt = &t
	}
	if ra.Valid {
		t := ra.Time
		a.ResumedAt = &t
	}
	return &a, nil
}

// SetAgentOfflineAlert liga ou desliga o aviso de offline do agente (0.0.70).
func (s *Store) SetAgentOfflineAlert(ctx context.Context, id int64, on bool) error {
	res, err := s.DB.ExecContext(ctx, "UPDATE agents SET offline_alert=? WHERE id=?", on, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.AgentByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// PauseAgent põe o servidor em manutenção (0.0.70); sem efeito se já estiver pausado.
func (s *Store) PauseAgent(ctx context.Context, id int64, by string, at time.Time) error {
	if _, err := s.AgentByID(ctx, id); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, "UPDATE agents SET paused_at=?, paused_by=? WHERE id=? AND paused_at IS NULL", at.UTC(), by, id)
	return err
}

// ResumeAgent tira o servidor da manutenção (0.0.70): os horários até agora não são cobrados como perdidos.
func (s *Store) ResumeAgent(ctx context.Context, id int64, at time.Time) error {
	if _, err := s.AgentByID(ctx, id); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, "UPDATE agents SET paused_at=NULL, paused_by='', resumed_at=? WHERE id=? AND paused_at IS NOT NULL", at.UTC(), id)
	return err
}

// CreateEnrollToken registra (só o hash de) um token de matrícula de uso único.
func (s *Store) CreateEnrollToken(ctx context.Context, tokenHash, name string, createdBy int64, expires time.Time) error {
	return s.CreateEnrollTokenAt(ctx, tokenHash, name, "", createdBy, expires)
}

// CreateEnrollTokenAt registra o token junto com o endereço (host:porta) onde o Server vai conectar no novo agente.
func (s *Store) CreateEnrollTokenAt(ctx context.Context, tokenHash, name, address string, createdBy int64, expires time.Time) error {
	var by any
	if createdBy > 0 {
		by = createdBy
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM agents WHERE name=?", name).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrDuplicate
	}
	_, err := s.DB.ExecContext(ctx, "INSERT INTO enrollment_tokens (token_hash, name, address, created_by, expires_at) VALUES (?,?,?,?,?)", tokenHash, name, address, by, expires.UTC())
	return err
}

type PendingToken struct {
	TeamID    int64     `json:"team_id"`
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Address   string    `json:"address"`
}

func (s *Store) ListPendingTokens(ctx context.Context) ([]PendingToken, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id, name, created_at, expires_at, address, COALESCE(team_id,0) FROM enrollment_tokens WHERE used_at IS NULL AND expires_at > UTC_TIMESTAMP() ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PendingToken{}
	for rows.Next() {
		var t PendingToken
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.ExpiresAt, &t.Address, &t.TeamID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteToken(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM enrollment_tokens WHERE id=? AND used_at IS NULL", id)
	return err
}

// Enroll consome o token (uso único, atômico) e cria o agente. Devolve ErrNotFound se o token for inválido,
// expirado ou já usado.
func (s *Store) Enroll(ctx context.Context, tokenHash, hostname, os_, arch, version, ip, credHash string) (*Agent, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var tokID int64
	var name, address string
	var team sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT id, name, address, team_id FROM enrollment_tokens WHERE token_hash=? AND used_at IS NULL AND expires_at > UTC_TIMESTAMP() FOR UPDATE", tokenHash).Scan(&tokID, &name, &address, &team)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO agents (name, hostname, os, arch, agent_version, ip, credential_hash, last_seen_at, address, team_id) VALUES (?,?,?,?,?,?,?, UTC_TIMESTAMP(), ?, ?)",
		name, hostname, os_, arch, version, ip, credHash, address, team) // o agente nasce na equipe do token (0.0.87)
	if err != nil {
		if isDup(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, "UPDATE enrollment_tokens SET used_at=UTC_TIMESTAMP(), agent_id=? WHERE id=?", id, tokID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.AgentByID(ctx, id)
}

func (s *Store) AgentByID(ctx context.Context, id int64) (*Agent, error) {
	return scanAgent(s.DB.QueryRowContext(ctx, "SELECT "+agentCols+" FROM agents WHERE id=?", id))
}

func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+agentCols+" FROM agents ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Agent{}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// TouchAgent atualiza o "visto por último" e os dados informados no Hello.
func (s *Store) TouchAgent(ctx context.Context, id int64, hostname, os_, arch, version string, docker bool, ip string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE agents SET hostname=?, os=?, arch=?, agent_version=?, docker_available=?, ip=?, last_seen_at=UTC_TIMESTAMP() WHERE id=?",
		hostname, os_, arch, version, docker, ip, id)
	return err
}

func (s *Store) Seen(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE agents SET last_seen_at=UTC_TIMESTAMP() WHERE id=?", id)
	return err
}

func (s *Store) RenameAgent(ctx context.Context, id int64, name string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE agents SET name=? WHERE id=?", name, id)
	if isDup(err) {
		return ErrDuplicate
	}
	return err
}

func (s *Store) RevokeAgent(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE agents SET revoked_at=UTC_TIMESTAMP() WHERE id=? AND revoked_at IS NULL", id)
	return err
}

func (s *Store) DeleteAgent(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM agents WHERE id=?", id)
	return err
}

// SetAgentAddress muda o endereço (host:porta) onde o Server conecta no agente.
func (s *Store) SetAgentAddress(ctx context.Context, id int64, address string) error {
	res, err := s.DB.ExecContext(ctx, "UPDATE agents SET address=? WHERE id=?", address, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.AgentByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// DialTarget é um endereço que o Server deve manter conectado: um agente ativo ou um token ainda não usado.
type DialTarget struct {
	Address string
	AgentID int64 // 0 = token pendente
	Name    string
}

// DialTargets lista os endereços que o Server deve conectar (agentes não revogados e tokens pendentes que têm endereço).
func (s *Store) DialTargets(ctx context.Context) ([]DialTarget, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT address, id, name FROM agents WHERE revoked_at IS NULL AND address <> ''
		UNION ALL SELECT address, 0, name FROM enrollment_tokens WHERE used_at IS NULL AND expires_at > UTC_TIMESTAMP() AND address <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DialTarget
	for rows.Next() {
		var t DialTarget
		if err := rows.Scan(&t.Address, &t.AgentID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AgentNameExists diz se há um agente com esse nome (ativo ou revogado).
func (s *Store) AgentNameExists(ctx context.Context, name string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM agents WHERE name=?", name).Scan(&n)
	return n > 0, err
}

// ReplacePendingToken troca os tokens ainda não usados de um agente por um novo (matrícula automática do agente local).
func (s *Store) ReplacePendingToken(ctx context.Context, tokenHash, name, address string, expires time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM enrollment_tokens WHERE name=? AND used_at IS NULL", name); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO enrollment_tokens (token_hash, name, address, expires_at) VALUES (?,?,?,?)", tokenHash, name, address, expires.UTC()); err != nil {
		return err
	}
	return tx.Commit()
}
