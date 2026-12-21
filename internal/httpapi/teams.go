package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Equipes (0.0.87). O escopo do usuário (store.Scope) é calculado em cada pedido, em authed, e fica em cu.Scope e no
// contexto do pedido. As rotas com um item no caminho passam por guard, que responde 404 (e não 403, para nem revelar
// que o item existe) quando ele é de fora do escopo. As listas filtram pelo escopo, e as referências no corpo dos pedidos
// (agente do job, storages, cópias) são conferidas com cu.Scope.

type resKind int

const (
	resAgent   resKind = iota + 1 // {id} = agente
	resJob                        // {id} = job (vale o agente do job)
	resRun                        // {id} = execução (vale o agente da execução)
	resRestore                    // {id} = restauração (vale o servidor de origem do backup)
	resCloud                      // {id} = storage
	resToken                      // {id} = token de matrícula pendente (vale a equipe do token)
	resChannel                    // {id} = destinatário de notificações (vale a equipe dele; 0.0.90)
	resSender                     // {id} = remetente (SMTP ou bot; vale a equipe dele; 0.0.90)
)

// guard deixa passar só o item do escopo do usuário. Quem enxerga tudo passa direto.
func (s *Server) guard(k resKind, h func(http.ResponseWriter, *http.Request, *ctxUser)) func(http.ResponseWriter, *http.Request, *ctxUser) {
	return func(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
		if cu.Scope.All {
			h(w, r, cu)
			return
		}
		id, ok := pathID(r)
		if !ok {
			writeErr(w, 400, "id inválido")
			return
		}
		if !s.visible(r.Context(), cu.Scope, k, id) {
			writeErr(w, 404, "não encontrado")
			return
		}
		h(w, r, cu)
	}
}

func (s *Server) visible(ctx context.Context, sc store.Scope, k resKind, id int64) bool {
	if sc.All {
		return true
	}
	switch k {
	case resAgent:
		return sc.Agent(id)
	case resJob:
		j, err := s.Store.GetJob(ctx, id)
		return err == nil && sc.Agent(j.AgentID)
	case resRun:
		run, err := s.Store.GetRun(ctx, id)
		return err == nil && sc.Agent(run.AgentID)
	case resRestore:
		x, err := s.Store.RestoreByID(ctx, id)
		return err == nil && sc.Agent(x.SourceAgentID)
	case resCloud:
		return sc.Cloud(id)
	case resToken:
		t, err := s.Store.TokenTeam(ctx, id)
		return err == nil && t > 0 && sc.Team(t)
	case resChannel:
		c, err := s.Store.GetChannel(ctx, id)
		return err == nil && seesTeam(sc, c.TeamID)
	case resSender:
		x, err := s.Store.GetSender(ctx, id)
		return err == nil && seesTeam(sc, x.TeamID)
	}
	return false
}

// listTeams: o administrador vê todas, com agentes, storages e membros; os outros, só o nome das equipes deles (para
// escolher em qual equipe nasce o agente novo).
func (s *Server) listTeams(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	ts, err := s.Store.ListTeams(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	out := []store.Team{}
	for _, t := range ts {
		if cu.User.Role == "admin" {
			out = append(out, t)
			continue
		}
		if cu.Scope.All || cu.Scope.Team(t.ID) {
			out = append(out, store.Team{ID: t.ID, Name: t.Name, AgentIDs: []int64{}, CloudIDs: []int64{}, MemberIDs: []int64{}})
		}
	}
	writeJSON(w, 200, map[string]any{"teams": out})
}

type teamIn struct {
	Name      string  `json:"name"`
	AgentIDs  []int64 `json:"agent_ids"`
	CloudIDs  []int64 `json:"cloud_ids"`
	MemberIDs []int64 `json:"member_ids"`
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.saveTeam(w, r, cu, 0)
}

func (s *Server) updateTeam(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	s.saveTeam(w, r, cu, id)
}

func (s *Server) saveTeam(w http.ResponseWriter, r *http.Request, cu *ctxUser, id int64) {
	var in teamIn
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 100 {
		writeErr(w, 400, "dê um nome à equipe (até 100 caracteres)")
		return
	}
	ctx := r.Context()
	ags, _ := s.Store.ListAgents(ctx)
	okAgent := map[int64]bool{}
	for _, a := range ags {
		okAgent[a.ID] = true
	}
	cls, _ := s.Store.ListClouds(ctx)
	okCloud := map[int64]bool{}
	for _, c := range cls {
		okCloud[c.ID] = true
	}
	us, _ := s.Store.ListUsers(ctx)
	okUser := map[int64]bool{}
	for _, u := range us {
		okUser[u.ID] = true
	}
	for _, a := range in.AgentIDs {
		if !okAgent[a] {
			writeErr(w, 400, "agente inválido")
			return
		}
	}
	for _, c := range in.CloudIDs {
		if !okCloud[c] {
			writeErr(w, 400, "storage inválido")
			return
		}
	}
	for _, u := range in.MemberIDs {
		if !okUser[u] {
			writeErr(w, 400, "usuário inválido")
			return
		}
	}
	t := &store.Team{ID: id, Name: in.Name, AgentIDs: in.AgentIDs, CloudIDs: in.CloudIDs, MemberIDs: in.MemberIDs}
	switch err := s.Store.SaveTeam(ctx, t); {
	case errors.Is(err, store.ErrDuplicate):
		writeErr(w, 409, "já existe uma equipe com esse nome")
		return
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, "equipe não encontrada")
		return
	case err != nil:
		writeErr(w, 500, "erro interno")
		return
	}
	action := "team.updated"
	if id == 0 {
		action = "team.created"
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, action, t.Name+": "+strconv.Itoa(len(t.AgentIDs))+" agente(s), "+strconv.Itoa(len(t.CloudIDs))+" storage(s), "+strconv.Itoa(len(t.MemberIDs))+" membro(s)", s.clientIP(r))
	code := 200
	if id == 0 {
		code = 201
	}
	writeJSON(w, code, map[string]int64{"id": t.ID})
}

func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	names, _ := s.Store.TeamNames(r.Context())
	if err := s.Store.DeleteTeam(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "equipe não encontrada")
			return
		}
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "team.deleted", names[id], s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// setUserTeams grava se o usuário enxerga todas as equipes ou só as escolhidas.
func (s *Server) setUserTeams(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		AllTeams bool    `json:"all_teams"`
		TeamIDs  []int64 `json:"team_ids"`
	}
	if !ok || !decode(w, r, &in) {
		if !ok {
			writeErr(w, 400, "id inválido")
		}
		return
	}
	u, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "usuário não encontrado")
		return
	}
	if u.Source != "" && u.Source != "local" { // 0.0.88: vêm das permissões, a cada login, como o perfil
		writeErr(w, 409, "as equipes deste usuário vêm das permissões do "+map[string]string{"ad": "Active Directory", "oidc": "login da empresa"}[u.Source]+": mude-as lá")
		return
	}
	names, _ := s.Store.TeamNames(r.Context())
	var list []string
	for _, t := range in.TeamIDs {
		n, ok := names[t]
		if !ok {
			writeErr(w, 400, "equipe inválida")
			return
		}
		list = append(list, n)
	}
	if err := s.Store.SetUserTeams(r.Context(), id, in.AllTeams, in.TeamIDs); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	what := "todas as equipes"
	if !in.AllTeams {
		what = "equipes: " + strings.Join(list, ", ")
		if len(list) == 0 {
			what = "nenhuma equipe"
		}
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "user.teams", u.Username+": "+what, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// setAgentTeam muda a equipe de um agente (0 = sem equipe).
func (s *Server) setAgentTeam(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		TeamID int64 `json:"team_id"`
	}
	if !ok || !decode(w, r, &in) {
		if !ok {
			writeErr(w, 400, "id inválido")
		}
		return
	}
	names, _ := s.Store.TeamNames(r.Context())
	if _, ok := names[in.TeamID]; in.TeamID != 0 && !ok {
		writeErr(w, 400, "equipe inválida")
		return
	}
	a, err := s.Store.AgentByID(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "agente não encontrado")
		return
	}
	if err := s.Store.SetAgentTeam(r.Context(), id, in.TeamID); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	what := "sem equipe"
	if in.TeamID > 0 {
		what = names[in.TeamID]
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "agent.team", a.Name+": "+what, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// tokenTeam decide a equipe do agente novo: quem não enxerga todas as equipes precisa escolher uma das dele (com uma
// só, ela vale); o administrador escolhe qualquer uma ou nenhuma.
func (s *Server) tokenTeam(ctx context.Context, cu *ctxUser, asked int64) (int64, string) {
	return s.newItemTeam(ctx, cu, asked, "do agente")
}

// newItemTeam decide a equipe de um item novo (agente ou storage, 0.0.88): as mesmas regras de tokenTeam.
func (s *Server) newItemTeam(ctx context.Context, cu *ctxUser, asked int64, what string) (int64, string) {
	if asked != 0 {
		names, _ := s.Store.TeamNames(ctx)
		if _, ok := names[asked]; !ok || !cu.Scope.Team(asked) {
			return 0, "equipe inválida"
		}
		return asked, ""
	}
	if cu.Scope.All {
		return 0, ""
	}
	ids := cu.Scope.TeamIDs()
	switch len(ids) {
	case 0:
		return 0, "você não está em nenhuma equipe: peça a um administrador para incluí-lo numa"
	case 1:
		return ids[0], ""
	}
	return 0, "escolha a equipe " + what
}

// setCloudTeam muda a equipe de um storage (só o administrador; 0 = nenhuma). Um storage fica em uma equipe só.
func (s *Server) setCloudTeam(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		TeamID int64 `json:"team_id"`
	}
	if !ok || !decode(w, r, &in) {
		if !ok {
			writeErr(w, 400, "id inválido")
		}
		return
	}
	names, _ := s.Store.TeamNames(r.Context())
	if _, ok := names[in.TeamID]; in.TeamID != 0 && !ok {
		writeErr(w, 400, "equipe inválida")
		return
	}
	a, err := s.Store.GetCloud(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "storage não encontrado")
		return
	}
	if err := s.Store.SetCloudTeam(r.Context(), id, in.TeamID); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	what := "sem equipe"
	if in.TeamID > 0 {
		what = names[in.TeamID]
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "cloud.team", a.Name+": "+what, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// placeNewCloud põe o storage recém-criado na equipe decidida antes (newItemTeam); sem equipe (0), não faz nada.
func (s *Server) placeNewCloud(ctx context.Context, id, team int64) error {
	if team == 0 {
		return nil
	}
	return s.Store.SetCloudTeam(ctx, id, team)
}

// jobRefsOK confere se o agente e os storages de um job (e das cópias e etapas) estão no escopo. Num job que já existe,
// um storage de fora que já estava nele pode continuar (o administrador o pôs lá).
func jobRefsOK(sc store.Scope, agentID int64, clouds []int64, before map[int64]bool) string {
	if sc.All {
		return ""
	}
	if agentID > 0 && !sc.Agent(agentID) {
		return "agente não encontrado"
	}
	for _, c := range clouds {
		if c > 0 && !sc.Cloud(c) && !before[c] {
			return "storage não encontrado"
		}
	}
	return ""
}

// jobScopeMsg confere o agente e os storages citados no corpo de um job (o principal, as cópias e os das etapas) com
// o escopo do usuário. old é o job que já existe (nil na criação): os storages que ele já usava podem continuar.
func (s *Server) jobScopeMsg(ctx context.Context, sc store.Scope, in jobIn, old *store.Job) string {
	if sc.All {
		return ""
	}
	var agent int64
	if in.AgentID != nil {
		agent = *in.AgentID
	}
	var clouds []int64
	if in.CloudAccountID != nil {
		clouds = append(clouds, *in.CloudAccountID)
	}
	if in.Copies != nil {
		for _, c := range *in.Copies {
			clouds = append(clouds, c.CloudAccountID)
		}
	}
	if in.Steps != nil {
		for _, st := range *in.Steps {
			if st.Storage != nil {
				clouds = append(clouds, st.Storage.CloudAccountID)
			}
		}
	}
	before := map[int64]bool{}
	if old != nil {
		copies, _ := s.Store.AllJobCopies(ctx)
		jobs, _ := s.Store.ListJobs(ctx)
		for _, j := range jobs {
			if j.ID != old.ID && (j.ParentID == nil || *j.ParentID != old.ID) {
				continue
			}
			if j.CloudAccountID != nil {
				before[*j.CloudAccountID] = true
			}
			for _, c := range copies[j.ID] {
				before[c.CloudAccountID] = true
			}
		}
	}
	return jobRefsOK(sc, agent, clouds, before)
}

// ---------------------------------------------------------------- equipes pelas permissões (0.0.88)

// mapTeamsIn é o que uma permissão do AD ou do login federado dá de equipes: todas (all_teams) ou só team_ids.
// AllTeams nulo = não muda (numa permissão nova, fica "todas", como até a 0.0.87).
type mapTeamsIn struct {
	AllTeams *bool   `json:"all_teams"`
	TeamIDs  []int64 `json:"team_ids"`
}

func (m mapTeamsIn) describe() string {
	switch {
	case m.AllTeams == nil:
		return ""
	case *m.AllTeams:
		return " (todas as equipes)"
	default:
		return " (" + strconv.Itoa(len(m.TeamIDs)) + " equipe(s))"
	}
}

// checkMapTeams confere que as equipes existem.
func (s *Server) checkMapTeams(ctx context.Context, m *mapTeamsIn) string {
	if m.AllTeams == nil || *m.AllTeams {
		m.TeamIDs = nil
		return ""
	}
	names, err := s.Store.TeamNames(ctx)
	if err != nil {
		return "erro interno"
	}
	for _, t := range m.TeamIDs {
		if _, ok := names[t]; !ok {
			return "equipe não encontrada"
		}
	}
	return ""
}

// applyLoginTeams põe nas equipes de um usuário do AD ou do login federado o que as permissões que casaram dão.
func (s *Server) applyLoginTeams(ctx context.Context, u *store.User, all []bool, teams [][]int64) error {
	a, ids := store.TeamsOfMatched(all, teams)
	if u.Role == "admin" {
		a, ids = true, nil
	}
	if err := s.Store.SetUserTeams(ctx, u.ID, a, ids); err != nil {
		return err
	}
	u.AllTeams = a
	return nil
}
