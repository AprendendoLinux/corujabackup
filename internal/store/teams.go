package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

// Equipes (0.0.87): uma equipe agrupa agentes (cada agente em no máximo uma) e storages (um storage pode servir a
// várias equipes). O usuário que não enxerga todas as equipes só vê, na interface e na API, os agentes das equipes dele
// (e, por eles, os jobs, as execuções e as restaurações) e os storages delas.

type Team struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	AgentIDs  []int64 `json:"agent_ids"`
	CloudIDs  []int64 `json:"cloud_ids"`
	MemberIDs []int64 `json:"member_ids"`
}

// Scope é o que um usuário enxerga. All = tudo (administrador, ou usuário com "todas as equipes"). Com All falso, só
// os agentes e os storages das equipes dele; sem equipe, nada.
type Scope struct {
	All    bool
	Teams  map[int64]bool
	Agents map[int64]bool
	Clouds map[int64]bool
}

// ScopeAll é o escopo de quem enxerga tudo.
var ScopeAll = Scope{All: true}

func (sc Scope) Agent(id int64) bool { return sc.All || sc.Agents[id] }
func (sc Scope) Cloud(id int64) bool { return sc.All || sc.Clouds[id] }
func (sc Scope) Team(id int64) bool  { return sc.All || sc.Teams[id] }

// AgentIDs devolve os agentes do escopo (nil com All).
func (sc Scope) AgentIDs() []int64 {
	if sc.All {
		return nil
	}
	return sortedKeys(sc.Agents)
}

// TeamIDs devolve as equipes do escopo, em ordem (nil com All).
func (sc Scope) TeamIDs() []int64 {
	if sc.All {
		return nil
	}
	return sortedKeys(sc.Teams)
}

func sortedKeys(m map[int64]bool) []int64 {
	out := make([]int64, 0, len(m))
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out
}

type scopeKey struct{}

// WithScope guarda o escopo do usuário no contexto do pedido.
func WithScope(ctx context.Context, sc Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, sc)
}

// ScopeFrom lê o escopo do contexto. Sem escopo (tarefas internas do Server, sem usuário), vale tudo.
func ScopeFrom(ctx context.Context) Scope {
	if sc, ok := ctx.Value(scopeKey{}).(Scope); ok {
		return sc
	}
	return ScopeAll
}

// ScopeOf calcula o escopo de um usuário: os agentes e os storages das equipes dele. Nada é compartilhado entre equipes
// (cada agente e cada storage ficam em uma só).
func (s *Store) ScopeOf(ctx context.Context, u *User) (Scope, error) {
	if u == nil {
		return Scope{}, errors.New("sem usuário")
	}
	if u.Role == "admin" || u.AllTeams {
		return ScopeAll, nil
	}
	sc := Scope{Teams: map[int64]bool{}, Agents: map[int64]bool{}, Clouds: map[int64]bool{}}
	rows, err := s.DB.QueryContext(ctx, "SELECT team_id FROM user_teams WHERE user_id=?", u.ID)
	if err != nil {
		return sc, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return sc, err
		}
		sc.Teams[id] = true
	}
	rows.Close()
	if len(sc.Teams) == 0 {
		return sc, rows.Err()
	}
	in, args := inList(sortedKeys(sc.Teams))
	if err := s.collect(ctx, &sc.Agents, "SELECT id FROM agents WHERE team_id IN ("+in+")", args...); err != nil {
		return sc, err
	}
	if err := s.collect(ctx, &sc.Clouds, "SELECT cloud_account_id FROM team_storages WHERE team_id IN ("+in+")", args...); err != nil {
		return sc, err
	}
	return sc, nil
}

func (s *Store) collect(ctx context.Context, dst *map[int64]bool, q string, args ...any) error {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		(*dst)[id] = true
	}
	return rows.Err()
}

func inList(ids []int64) (string, []any) {
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i], args[i] = "?", id
	}
	return strings.Join(ph, ","), args
}

// ListTeams devolve as equipes com os agentes, os storages e os membros de cada uma.
func (s *Store) ListTeams(ctx context.Context) ([]Team, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id, name FROM teams ORDER BY name")
	if err != nil {
		return nil, err
	}
	out := []Team{}
	idx := map[int64]int{}
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			rows.Close()
			return nil, err
		}
		t.AgentIDs, t.CloudIDs, t.MemberIDs = []int64{}, []int64{}, []int64{}
		idx[t.ID] = len(out)
		out = append(out, t)
	}
	rows.Close()
	add := func(q string, f func(t *Team, id int64)) error {
		rs, err := s.DB.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rs.Close()
		for rs.Next() {
			var tid, id int64
			if err := rs.Scan(&tid, &id); err != nil {
				return err
			}
			if i, ok := idx[tid]; ok {
				f(&out[i], id)
			}
		}
		return rs.Err()
	}
	if err := add("SELECT team_id, id FROM agents WHERE team_id IS NOT NULL ORDER BY name", func(t *Team, id int64) { t.AgentIDs = append(t.AgentIDs, id) }); err != nil {
		return nil, err
	}
	if err := add("SELECT team_id, cloud_account_id FROM team_storages ORDER BY cloud_account_id", func(t *Team, id int64) { t.CloudIDs = append(t.CloudIDs, id) }); err != nil {
		return nil, err
	}
	if err := add("SELECT team_id, user_id FROM user_teams ORDER BY user_id", func(t *Team, id int64) { t.MemberIDs = append(t.MemberIDs, id) }); err != nil {
		return nil, err
	}
	return out, nil
}

// TeamNames devolve o nome de cada equipe.
func (s *Store) TeamNames(ctx context.Context) (map[int64]string, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id, name FROM teams")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// SaveTeam cria (id 0) ou altera uma equipe, com os agentes, os storages e os membros. Um agente que estava em outra
// equipe passa para esta; um agente tirado da lista fica sem equipe.
func (s *Store) SaveTeam(ctx context.Context, t *Team) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if t.ID == 0 {
		res, err := tx.ExecContext(ctx, "INSERT INTO teams (name) VALUES (?)", t.Name)
		if err != nil {
			if isDup(err) {
				return ErrDuplicate
			}
			return err
		}
		t.ID, _ = res.LastInsertId()
	} else {
		res, err := tx.ExecContext(ctx, "UPDATE teams SET name=? WHERE id=?", t.Name, t.ID)
		if err != nil {
			if isDup(err) {
				return ErrDuplicate
			}
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var one int
			if err := tx.QueryRowContext(ctx, "SELECT 1 FROM teams WHERE id=?", t.ID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agents SET team_id=NULL WHERE team_id=?", t.ID); err != nil {
		return err
	}
	for _, id := range t.AgentIDs {
		if _, err := tx.ExecContext(ctx, "UPDATE agents SET team_id=? WHERE id=?", t.ID, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM team_storages WHERE team_id=?", t.ID); err != nil {
		return err
	}
	for _, id := range t.CloudIDs { // um storage fica em uma equipe só: sai da outra, se estava
		if _, err := tx.ExecContext(ctx, "REPLACE INTO team_storages (team_id, cloud_account_id) VALUES (?,?)", t.ID, id); err != nil {
			return err
		}
	}
	// só os usuários locais: os do AD e do login federado entram nas equipes pelas permissões, a cada login (0.0.88)
	if _, err := tx.ExecContext(ctx, "DELETE ut FROM user_teams ut JOIN users u ON u.id=ut.user_id WHERE ut.team_id=? AND u.source='local'", t.ID); err != nil {
		return err
	}
	for _, id := range t.MemberIDs {
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO user_teams (user_id, team_id) SELECT id, ? FROM users WHERE id=? AND source='local'", t.ID, id); err != nil {
			return err
		}
		// quem é marcado numa equipe passa a ver só as equipes dele (0.0.89): "Todas as equipes" continuava valendo por
		// cima, escondido na lista de Usuários, e a pessoa via tudo
		if _, err := tx.ExecContext(ctx, "UPDATE users SET all_teams=0 WHERE id=? AND source='local' AND role<>'admin'", id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.PruneNotifyLinks(ctx) // 0.0.90: agentes que mudaram de equipe perdem os responsáveis da equipe antiga
}

// DeleteTeam apaga a equipe: os agentes dela ficam sem equipe, e os membros perdem o acesso a eles (quem não enxerga
// todas as equipes e fica sem nenhuma não vê nada).
func (s *Store) DeleteTeam(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM teams WHERE id=?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// 0.0.90: os destinatários, os resumos e os remetentes da equipe vão junto (os vínculos dos destinatários saem em
	// cascata), e os vínculos que ficaram entre equipes diferentes são podados
	for _, q := range []string{"DELETE FROM notification_channels WHERE team_id=?", "DELETE FROM notification_rules WHERE team_id=?", "DELETE FROM notify_senders WHERE team_id=?"} {
		if _, err := s.DB.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return s.PruneNotifyLinks(ctx)
}

// PruneNotifyLinks (0.0.90) apaga os vínculos entre um destinatário de equipe e uma máquina ou job de outra equipe (ou
// sem equipe): responsáveis por agente, por roteador e destinatários do aviso de cada job. Roda depois de um agente
// mudar de equipe ou um job mudar de agente. Os destinatários do sistema (team_id 0) valem para qualquer máquina.
func (s *Store) PruneNotifyLinks(ctx context.Context) error {
	for _, q := range []string{
		`DELETE an FROM agent_notify an JOIN agents a ON a.id=an.agent_id JOIN notification_channels c ON c.id=an.channel_id
  WHERE c.team_id<>0 AND c.team_id<>IFNULL(a.team_id,0)`,
		`DELETE jr FROM job_recipients jr JOIN jobs j ON j.id=jr.job_id JOIN agents a ON a.id=j.agent_id JOIN notification_channels c ON c.id=jr.channel_id
  WHERE c.team_id<>0 AND c.team_id<>IFNULL(a.team_id,0)`,
		`DELETE rn FROM router_notify rn JOIN jobs j ON j.id=rn.job_id JOIN agents a ON a.id=j.agent_id JOIN notification_channels c ON c.id=rn.channel_id
  WHERE c.team_id<>0 AND c.team_id<>IFNULL(a.team_id,0)`,
	} {
		if _, err := s.DB.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// UserTeams devolve as equipes de um usuário.
func (s *Store) UserTeams(ctx context.Context, userID int64) ([]int64, error) {
	out := map[int64]bool{}
	if err := s.collect(ctx, &out, "SELECT team_id FROM user_teams WHERE user_id=?", userID); err != nil {
		return nil, err
	}
	return sortedKeys(out), nil
}

// AllUserTeams devolve as equipes de cada usuário.
func (s *Store) AllUserTeams(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT user_id, team_id FROM user_teams ORDER BY team_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var u, t int64
		if err := rows.Scan(&u, &t); err != nil {
			return nil, err
		}
		out[u] = append(out[u], t)
	}
	return out, rows.Err()
}

// SetUserTeams grava se o usuário enxerga todas as equipes e, se não, quais.
func (s *Store) SetUserTeams(ctx context.Context, userID int64, all bool, teams []int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE users SET all_teams=? WHERE id=?", all, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM user_teams WHERE user_id=?", userID); err != nil {
		return err
	}
	if !all {
		for _, t := range teams {
			if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO user_teams (user_id, team_id) VALUES (?,?)", userID, t); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// SetAgentTeam muda a equipe de um agente (0 = sem equipe).
func (s *Store) SetAgentTeam(ctx context.Context, agentID, teamID int64) error {
	var t any
	if teamID > 0 {
		t = teamID
	}
	res, err := s.DB.ExecContext(ctx, "UPDATE agents SET team_id=? WHERE id=?", t, agentID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.AgentByID(ctx, agentID); err != nil {
			return err
		}
	}
	return s.PruneNotifyLinks(ctx) // 0.0.90: perde os responsáveis da equipe antiga
}

// SetTokenTeam grava a equipe em que o agente do token vai nascer.
func (s *Store) SetTokenTeam(ctx context.Context, tokenHash string, teamID int64) error {
	var t any
	if teamID > 0 {
		t = teamID
	}
	_, err := s.DB.ExecContext(ctx, "UPDATE enrollment_tokens SET team_id=? WHERE token_hash=?", t, tokenHash)
	return err
}

// TokenTeam devolve a equipe de um token ainda não usado (0 = sem equipe).
func (s *Store) TokenTeam(ctx context.Context, id int64) (int64, error) {
	var t sql.NullInt64
	err := s.DB.QueryRowContext(ctx, "SELECT team_id FROM enrollment_tokens WHERE id=? AND used_at IS NULL", id).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return t.Int64, err
}

// CloudTeams devolve as equipes de cada storage.
func (s *Store) CloudTeams(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT cloud_account_id, team_id FROM team_storages ORDER BY team_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var c, t int64
		if err := rows.Scan(&c, &t); err != nil {
			return nil, err
		}
		out[c] = append(out[c], t)
	}
	return out, rows.Err()
}

// DeleteTokenByHash apaga um token ainda não usado.
func (s *Store) DeleteTokenByHash(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM enrollment_tokens WHERE token_hash=? AND used_at IS NULL", tokenHash)
	return err
}

// ---------------------------------------------------------------- equipes pelas permissões (0.0.88)

// mappingTeams lê as equipes de cada permissão (ad_mapping_teams ou fed_mapping_teams).
func (s *Store) mappingTeams(ctx context.Context, table string) (map[int64][]int64, error) {
	if table != "ad_mapping_teams" && table != "fed_mapping_teams" {
		return nil, errors.New("tabela inválida")
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT mapping_id, team_id FROM "+table+" ORDER BY team_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var m, t int64
		if err := rows.Scan(&m, &t); err != nil {
			return nil, err
		}
		out[m] = append(out[m], t)
	}
	return out, rows.Err()
}

// setMappingTeams grava o que uma permissão enxerga: todas as equipes ou só as escolhidas.
func (s *Store) setMappingTeams(ctx context.Context, mapTable, teamTable string, id int64, all bool, teams []int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE "+mapTable+" SET all_teams=? WHERE id=?", all, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var x int
		if errors.Is(tx.QueryRowContext(ctx, "SELECT 1 FROM "+mapTable+" WHERE id=?", id).Scan(&x), sql.ErrNoRows) {
			return ErrNotFound
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+teamTable+" WHERE mapping_id=?", id); err != nil {
		return err
	}
	if !all {
		for _, t := range teams {
			if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO "+teamTable+" (mapping_id, team_id) VALUES (?,?)", id, t); err != nil {
				if isFK(err) {
					return ErrNotFound
				}
				return err
			}
		}
	}
	return tx.Commit()
}

// SetADMappingTeams grava as equipes de uma permissão do AD.
func (s *Store) SetADMappingTeams(ctx context.Context, id int64, all bool, teams []int64) error {
	return s.setMappingTeams(ctx, "ad_role_mappings", "ad_mapping_teams", id, all, teams)
}

// SetFedMappingTeams grava as equipes de uma permissão do login federado (do provedor providerID).
func (s *Store) SetFedMappingTeams(ctx context.Context, providerID, id int64, all bool, teams []int64) error {
	var x int
	if errors.Is(s.DB.QueryRowContext(ctx, "SELECT 1 FROM fed_role_mappings WHERE id=? AND provider_id=?", id, providerID).Scan(&x), sql.ErrNoRows) {
		return ErrNotFound
	}
	return s.setMappingTeams(ctx, "fed_role_mappings", "fed_mapping_teams", id, all, teams)
}

// TeamsOfMatched soma o que as permissões que casaram no login dão: todas as equipes, se alguma der todas; senão, a
// união das equipes delas.
func TeamsOfMatched(all []bool, teams [][]int64) (bool, []int64) {
	seen := map[int64]bool{}
	out := []int64{}
	for i, a := range all {
		if a {
			return true, nil
		}
		for _, t := range teams[i] {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return false, out
}

// SetCloudTeam põe um storage numa equipe (0 = nenhuma); um storage fica em uma equipe só.
func (s *Store) SetCloudTeam(ctx context.Context, cloudID, teamID int64) error {
	if teamID == 0 {
		_, err := s.DB.ExecContext(ctx, "DELETE FROM team_storages WHERE cloud_account_id=?", cloudID)
		return err
	}
	_, err := s.DB.ExecContext(ctx, "REPLACE INTO team_storages (team_id, cloud_account_id) VALUES (?,?)", teamID, cloudID)
	if isFK(err) {
		return ErrNotFound
	}
	return err
}
