package httpapi

// Avisos (0.0.85):
//   - Notificações › Resumos: os resumos consolidados (diário, semanal ou mensal). Cada destinatário de um resumo recebe
//     o próprio, só com os agentes e os roteadores de que é responsável.
//   - O aviso de cada execução fica no job: quem recebe e em quais eventos (falha, aviso, sucesso).
//   - Os responsáveis por um agente (o sino em Agentes) ou por um roteador MikroTik com backup individual (o sino em
//     Jobs) recebem o aviso de offline e o de que o agente voltou, e têm aquilo nos resumos deles.

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

type summaryIn struct {
	ID           int64    `json:"id"` // 0 = novo
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Freq         string   `json:"freq"`      // daily | weekly | monthly
	Weekday      int      `json:"weekday"`   // semanal: 0 = domingo
	MonthDay     int      `json:"month_day"` // mensal: 1 a 28; 0 = último dia do mês
	Times        []string `json:"times"`     // diário: um ou mais; semanal e mensal: um
	Timezone     string   `json:"timezone"`
	ChannelIDs   []int64  `json:"channel_ids"`
	OnlyProblems bool     `json:"only_problems"`
	AttachPDF    bool     `json:"attach_pdf"`
	AttachLogs   bool     `json:"attach_logs"`
	WaitMinutes  int      `json:"wait_minutes"`
	TeamID       int64    `json:"team_id"` // 0.0.90: a equipe do resumo (0 = do sistema); no resumo novo, a escolhida
}

type strategy struct {
	Summaries []summaryIn `json:"summaries"`
}

// strategyView é a tela dos resumos: os resumos e, de cada destinatário, do que é responsável.
type strategyView struct {
	Summaries []summaryIn        `json:"summaries"`
	Agents    map[string][]int64 `json:"agents"`  // destinatário → agentes de que é responsável
	Routers   map[string][]int64 `json:"routers"` // destinatário → roteadores (jobs MikroTik individuais)
}

// summaryRuleName é o nome (único) da regra de um resumo.
func summaryRuleName(name string) string { return "Resumo consolidado: " + name }

// visibleSummaries devolve as regras dos resumos que a pessoa vê (0.0.90).
func (s *Server) visibleSummaries(ctx context.Context, sc store.Scope) ([]store.Rule, error) {
	sums, err := s.Store.ManagedRules(ctx, "summary")
	if err != nil {
		return nil, err
	}
	out := []store.Rule{}
	for _, r := range sums {
		if seesTeam(sc, r.TeamID) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Server) loadStrategy(ctx context.Context, sc store.Scope) (strategy, error) {
	st := strategy{Summaries: []summaryIn{}}
	sums, err := s.visibleSummaries(ctx, sc)
	if err != nil {
		return st, err
	}
	for _, r := range sums {
		p := r.Params
		times := p.Times
		if len(times) == 0 && p.Time != "" {
			times = []string{p.Time}
		}
		name := p.Label
		if name == "" {
			name = "Todos os servidores"
		}
		freq := p.Freq
		if freq == "" {
			freq = "daily"
		}
		st.Summaries = append(st.Summaries, summaryIn{ID: r.ID, Name: name, Enabled: r.Enabled, Freq: freq, Weekday: p.Weekday, MonthDay: p.MonthDay, Times: nonNil(times), Timezone: p.Timezone,
			ChannelIDs: s.visibleChannelIDs(ctx, sc, r.ChannelIDs), OnlyProblems: p.OnlyProblems, AttachPDF: p.AttachPDF, AttachLogs: p.AttachLogs, WaitMinutes: p.WaitMin, TeamID: r.TeamID})
	}
	return st, nil
}

func (s *Server) strategyView(ctx context.Context, sc store.Scope) (strategyView, error) {
	st, err := s.loadStrategy(ctx, sc)
	v := strategyView{Summaries: st.Summaries, Agents: map[string][]int64{}, Routers: map[string][]int64{}}
	if err != nil {
		return v, err
	}
	agentsOf, routersOf, err := s.Store.Responsibilities(ctx)
	if err != nil {
		return v, err
	}
	key := func(id int64) string { return strconv.FormatInt(id, 10) }
	vis := map[int64]bool{}
	for _, id := range s.visibleChannelIDs(ctx, sc, mapKeys(agentsOf, routersOf)) {
		vis[id] = true
	}
	for c, ids := range agentsOf {
		if vis[c] {
			v.Agents[key(c)] = s.scopeAgents(sc, ids)
		}
	}
	for c, ids := range routersOf {
		if vis[c] {
			v.Routers[key(c)] = s.scopeJobs(ctx, sc, ids)
		}
	}
	return v, nil
}

func mapKeys(ms ...map[int64][]int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, m := range ms {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// scopeAgents e scopeJobs filtram ids pelo escopo (0.0.90).
func (s *Server) scopeAgents(sc store.Scope, ids []int64) []int64 {
	out := []int64{}
	for _, id := range ids {
		if sc.Agent(id) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) scopeJobs(ctx context.Context, sc store.Scope, ids []int64) []int64 {
	if sc.All {
		return ids
	}
	out := []int64{}
	for _, id := range ids {
		if s.visible(ctx, sc, resJob, id) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) getStrategy(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	v, err := s.strategyView(r.Context(), cu.Scope)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, v)
}

var strategyEvents = map[string]bool{"failed": true, "warning": true, "ok": true}

// checkChannels confere as listas escolhidas (existem, sem repetição, no escopo de quem grava e, com fits, que podem
// ser ligados ao item: 0.0.90).
func (s *Server) checkChannels(ctx context.Context, sc store.Scope, fits func(store.Channel) bool, ids []int64, needOne bool, what string) ([]int64, string) {
	chans, err := s.Store.ListChannels(ctx)
	if err != nil {
		return nil, "erro interno"
	}
	ok := map[int64]bool{}
	for _, c := range chans {
		ok[c.ID] = seesTeam(sc, c.TeamID) && (fits == nil || fits(c))
	}
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if !ok[id] {
			return nil, what + ": destinatário não encontrado"
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if needOne && len(out) == 0 {
		return nil, what + ": escolha pelo menos um destinatário"
	}
	return out, ""
}

func checkEvents(ev []string, what string) ([]string, string) {
	for _, e := range ev {
		if !strategyEvents[e] {
			return nil, what + ": evento inválido"
		}
	}
	return store.NormEvents(ev, store.JobEvents), ""
}

func (s *Server) saveStrategy(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in strategy
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if len(in.Summaries) > 30 {
		writeErr(w, 400, "Resumo: no máximo 30 resumos")
		return
	}
	// a equipe de cada resumo (0.0.90): o que já existe fica na equipe dele; o novo, na escolhida (ou na única da pessoa)
	old, err := s.visibleSummaries(ctx, cu.Scope)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	teamOf := map[int64]int64{}
	for _, r := range old {
		teamOf[r.ID] = r.TeamID
	}
	for i := range in.Summaries {
		sm := &in.Summaries[i]
		if sm.ID > 0 {
			t, ok := teamOf[sm.ID]
			if !ok {
				writeErr(w, 400, "Resumo "+sm.Name+": não encontrado (recarregue a página)")
				return
			}
			sm.TeamID = t
			continue
		}
		t, msg := s.newItemTeam(ctx, cu, sm.TeamID, "do resumo "+strings.TrimSpace(sm.Name))
		if msg != "" {
			writeErr(w, 400, msg)
			return
		}
		sm.TeamID = t
	}
	names := map[string]bool{}
	for i := range in.Summaries {
		if msg := s.checkSummary(ctx, cu.Scope, &in.Summaries[i], names); msg != "" {
			writeErr(w, 400, msg)
			return
		}
	}
	if msg, err := s.saveSummaries(ctx, cu.Scope, in.Summaries); err != nil {
		writeErr(w, 500, "erro interno")
		return
	} else if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "notify.strategy", strategySummary(in), s.clientIP(r))
	v, _ := s.strategyView(ctx, cu.Scope)
	writeJSON(w, 200, v)
}

var freqPT = map[string]string{"daily": "diário", "weekly": "semanal", "monthly": "mensal"}

func strategySummary(in strategy) string {
	var sums []string
	for _, x := range in.Summaries {
		on := "desligado"
		if x.Enabled {
			on = "ligado"
		}
		sums = append(sums, x.Name+" "+freqPT[x.Freq]+" "+on+" ("+strings.Join(x.Times, ",")+")")
	}
	return "resumos: " + strings.Join(sums, "; ")
}

// sendSummaryNow enfileira um resumo agora (para cada destinatário dele, com o que é de cada um).
func (s *Server) sendSummaryNow(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		ID int64 `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	rule, err := s.Store.GetRule(r.Context(), in.ID)
	if err != nil || rule.Managed != "summary" || !seesTeam(cu.Scope, rule.TeamID) {
		writeErr(w, 404, "resumo não encontrado: salve os resumos primeiro")
		return
	}
	if len(rule.ChannelIDs) == 0 {
		writeErr(w, 409, "escolha pelo menos um destinatário para este resumo e salve")
		return
	}
	if s.Notifier == nil {
		writeErr(w, 503, "serviço de notificações indisponível")
		return
	}
	if err := s.Notifier.QueueRuleNow(r.Context(), rule.ID); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.summary_now", rule.Params.Label, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// checkSummary confere e normaliza um resumo (nome único, frequência, horários, fuso, espera e destinatários).
func (s *Server) checkSummary(ctx context.Context, sc store.Scope, sm *summaryIn, names map[string]bool) string {
	sm.Name = strings.TrimSpace(sm.Name)
	if sm.Name == "" {
		return "Resumo: dê um nome a cada resumo (por exemplo, \"Diário\" ou \"Semanal da diretoria\")"
	}
	if len([]rune(sm.Name)) > 80 {
		return "Resumo: o nome vai até 80 caracteres"
	}
	if k := strconv.FormatInt(sm.TeamID, 10) + ":" + strings.ToLower(sm.Name); names[k] { // únicos por equipe (0.0.90)
		return "Resumo: já existe um resumo chamado " + sm.Name
	} else {
		names[k] = true
	}
	what := "Resumo " + sm.Name
	switch sm.Freq {
	case "", "daily":
		sm.Freq, sm.Weekday, sm.MonthDay = "daily", 0, 0
	case "weekly":
		if sm.Weekday < 0 || sm.Weekday > 6 {
			return what + ": dia da semana inválido"
		}
		sm.MonthDay = 0
	case "monthly":
		if sm.MonthDay < 0 || sm.MonthDay > 28 {
			return what + ": o dia do mês vai de 1 a 28 (ou o último dia do mês)"
		}
		sm.Weekday = 0
	default:
		return what + ": frequência inválida (diário, semanal ou mensal)"
	}
	seen := map[string]bool{}
	var times []string
	for _, t := range sm.Times {
		t = strings.TrimSpace(t)
		if !timeRE.MatchString(t) {
			return what + ": horário inválido (use HH:MM)"
		}
		if !seen[t] {
			seen[t] = true
			times = append(times, t)
		}
	}
	sort.Strings(times)
	if len(times) > 6 {
		return what + ": no máximo 6 horários por dia"
	}
	if sm.Freq != "daily" && len(times) > 1 {
		times = times[:1] // semanal e mensal: um horário
	}
	if sm.Enabled && len(times) == 0 {
		return what + ": escolha o horário"
	}
	sm.Times = nonNil(times)
	if sm.Timezone == "" {
		sm.Timezone = "America/Sao_Paulo"
	}
	if _, err := time.LoadLocation(sm.Timezone); err != nil {
		return what + ": fuso horário inválido"
	}
	if sm.WaitMinutes < 0 || sm.WaitMinutes > 240 {
		return what + ": a espera pelos jobs em andamento vai de 0 a 240 minutos"
	}
	var msg string
	// o resumo de uma equipe só tem destinatários dela; o do sistema, qualquer um (0.0.90)
	fits := func(c store.Channel) bool { return sm.TeamID == 0 || c.TeamID == sm.TeamID }
	if sm.ChannelIDs, msg = s.checkChannels(ctx, sc, fits, sm.ChannelIDs, sm.Enabled, what); msg != "" {
		return msg
	}
	return ""
}

func uniqIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// saveSummaries grava os resumos: atualiza os que vieram com id, cria os novos e apaga os que saíram da lista.
// Só os resumos que a pessoa vê entram (0.0.90): os das outras equipes ficam como estão.
func (s *Server) saveSummaries(ctx context.Context, sc store.Scope, in []summaryIn) (string, error) {
	old, err := s.visibleSummaries(ctx, sc)
	if err != nil {
		return "", err
	}
	known := map[int64]bool{}
	for _, r := range old {
		known[r.ID] = true
	}
	keep := map[int64]bool{}
	// os nomes são únicos: primeiro dá um nome provisório aos que continuam, para trocas de nome entre resumos não colidirem
	for _, sm := range in {
		if sm.ID > 0 {
			if !known[sm.ID] {
				return "Resumo " + sm.Name + ": não encontrado (recarregue a página)", nil
			}
			keep[sm.ID] = true
		}
	}
	for _, r := range old {
		if !keep[r.ID] {
			if err := s.Store.DeleteRule(ctx, r.ID); err != nil {
				return "", err
			}
			continue
		}
		r.Name = fmt.Sprintf("%s #%d", summaryRuleName("provisório"), r.ID)
		if err := s.Store.UpdateRule(ctx, &r); err != nil {
			return "", err
		}
	}
	for _, sm := range in {
		chans := sm.ChannelIDs
		if sm.ID > 0 { // os destinatários do resumo que a pessoa não vê continuam nele
			if cur, err := s.Store.GetRule(ctx, sm.ID); err == nil {
				chans = append(chans, s.hiddenChannels(ctx, sc, cur.ChannelIDs)...)
			}
		}
		r := &store.Rule{ID: sm.ID, TeamID: sm.TeamID, Name: summaryRuleName(sm.Name), Event: "daily_report", Managed: "summary", Enabled: sm.Enabled, JobIDs: []int64{}, ChannelIDs: chans,
			Params: store.RuleParams{Times: sm.Times, Timezone: sm.Timezone, OnlyProblems: sm.OnlyProblems, AttachPDF: sm.AttachPDF, AttachLogs: sm.AttachLogs, WaitMin: sm.WaitMinutes,
				Label: sm.Name, Freq: sm.Freq, Weekday: sm.Weekday, MonthDay: sm.MonthDay}}
		if sm.ID > 0 {
			err = s.Store.UpdateRule(ctx, r)
		} else {
			_, err = s.Store.CreateRule(ctx, r)
		}
		if err == store.ErrDuplicate {
			return "Resumo " + sm.Name + ": o nome já está em uso por outra regra", nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", nil
}

// ------------------------------------------------------------------ aviso de cada job

func (s *Server) getJobNotify(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	if _, err := s.Store.GetJob(r.Context(), id); err != nil {
		writeErr(w, 404, "job não encontrado")
		return
	}
	a, err := s.Store.GetJobAlerts(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	a.Recipients = s.visibleRecipients(r.Context(), cu.Scope, a.Recipients, true)
	writeJSON(w, 200, a)
}

type jobNotifyIn struct {
	Recipients []store.JobRecipient `json:"recipients"`
	AttachPDF  bool                 `json:"attach_pdf"`
	AttachLogs bool                 `json:"attach_logs"`
	ApplyAgent bool                 `json:"apply_agent"` // aplicar a todos os jobs do mesmo agente
}

func (s *Server) setJobNotify(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	var in jobNotifyIn
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	job, err := s.Store.GetJob(ctx, id)
	if err != nil {
		writeErr(w, 404, "job não encontrado")
		return
	}
	if job.ParentID != nil {
		writeErr(w, 409, "as etapas avisam junto com o job principal")
		return
	}
	ids := make([]int64, 0, len(in.Recipients))
	for i, rc := range in.Recipients {
		ev, msg := checkEvents(rc.Events, "Avisos do job")
		if msg != "" {
			writeErr(w, 400, msg)
			return
		}
		if len(ev) == 0 {
			writeErr(w, 400, "Avisos do job: escolha o que cada destinatário recebe (falhas, avisos e/ou sucessos)")
			return
		}
		in.Recipients[i] = store.JobRecipient{ChannelID: rc.ChannelID, Events: ev}
		ids = append(ids, rc.ChannelID)
	}
	team := s.agentTeam(ctx, job.AgentID)
	if _, msg := s.checkChannels(ctx, cu.Scope, func(c store.Channel) bool { return channelFits(c, team) }, ids, false, "Avisos do job"); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if _, err := notify.EnsureCarrier(ctx, s.Store, "job"); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	targets := []store.Job{*job}
	if in.ApplyAgent {
		all, err := s.Store.ListJobs(ctx)
		if err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
		for _, j := range store.TopLevel(all) {
			if j.AgentID == job.AgentID && j.ID != job.ID {
				targets = append(targets, j)
			}
		}
	}
	for _, j := range targets {
		// os destinatários do job que a pessoa não vê (do administrador) continuam (0.0.90)
		al := store.JobAlerts{Recipients: append([]store.JobRecipient{}, in.Recipients...), AttachPDF: in.AttachPDF, AttachLogs: in.AttachLogs}
		if !cu.Scope.All {
			cur, err := s.Store.GetJobAlerts(ctx, j.ID)
			if err != nil {
				writeErr(w, 500, "erro interno")
				return
			}
			al.Recipients = append(al.Recipients, s.visibleRecipients(ctx, cu.Scope, cur.Recipients, false)...)
		}
		if err := s.Store.SetJobAlerts(ctx, j.ID, al); err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
	}
	det := fmt.Sprintf("%s: %d destinatário(s)", job.Name, len(in.Recipients))
	if len(targets) > 1 {
		det += fmt.Sprintf(", aplicado a %d jobs do agente", len(targets))
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "job.notify", det, s.clientIP(r))
	writeJSON(w, 200, map[string]int{"jobs": len(targets)})
}

// ------------------------------------------------------------------ responsáveis

// visibleRecipients separa os destinatários de um job: want=true, os que a pessoa vê; false, os que ela não vê.
func (s *Server) visibleRecipients(ctx context.Context, sc store.Scope, rs []store.JobRecipient, want bool) []store.JobRecipient {
	out := []store.JobRecipient{}
	for _, rc := range rs {
		c, err := s.Store.GetChannel(ctx, rc.ChannelID)
		if err == nil && seesTeam(sc, c.TeamID) == want {
			out = append(out, rc)
		}
	}
	return out
}

// listAgentNotify devolve os responsáveis por cada agente e por cada roteador (só os que têm algum).
func (s *Server) listAgentNotify(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	ctx := r.Context()
	m, err := s.Store.AllAgentNotify(ctx)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	rn, err := s.Store.AllRouterNotify(ctx)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	agents, routers := map[string][]int64{}, map[string][]int64{}
	for id, ids := range m {
		if cu.Scope.Agent(id) {
			agents[strconv.FormatInt(id, 10)] = s.visibleChannelIDs(ctx, cu.Scope, ids)
		}
	}
	for id, ids := range rn {
		if len(s.scopeJobs(ctx, cu.Scope, []int64{id})) == 1 {
			routers[strconv.FormatInt(id, 10)] = s.visibleChannelIDs(ctx, cu.Scope, ids)
		}
	}
	writeJSON(w, 200, map[string]any{"agents": agents, "routers": routers})
}

// putChannelAgents grava de quais agentes e roteadores um destinatário é responsável.
func (s *Server) putChannelAgents(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		AgentIDs     []int64 `json:"agent_ids"`
		RouterJobIDs []int64 `json:"router_job_ids"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	ch, err := s.Store.GetChannel(ctx, id)
	if err != nil {
		writeErr(w, 404, "destinatário não encontrado")
		return
	}
	in.AgentIDs, in.RouterJobIDs = uniqIDs(in.AgentIDs), uniqIDs(in.RouterJobIDs)
	// 0.0.90: o destinatário de uma equipe só é responsável por máquinas dela; e só do que a pessoa vê
	for _, aid := range in.AgentIDs {
		a, err := s.Store.AgentByID(ctx, aid)
		if err != nil || !cu.Scope.Agent(aid) || (ch.TeamID != 0 && a.TeamID != ch.TeamID) {
			writeErr(w, 400, "agente não encontrado (ou de outra equipe)")
			return
		}
	}
	for _, jid := range in.RouterJobIDs {
		if msg := s.checkRouter(ctx, jid); msg != "" {
			writeErr(w, 400, msg)
			return
		}
		if !s.visible(ctx, cu.Scope, resJob, jid) || (ch.TeamID != 0 && s.jobTeam(ctx, jid) != ch.TeamID) {
			writeErr(w, 400, "roteador MikroTik não encontrado (ou de outra equipe)")
			return
		}
	}
	if _, err := notify.EnsureCarrier(ctx, s.Store, "offline"); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.Store.SetChannelAgents(ctx, id, in.AgentIDs); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.Store.SetChannelRouters(ctx, id, in.RouterJobIDs); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "notify.channel_agents", fmt.Sprintf("%s: %d agente(s), %d roteador(es)", ch.Name, len(in.AgentIDs), len(in.RouterJobIDs)), s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// checkRouter confere um roteador: um job MikroTik individual (o de uma etapa segue o agente do job principal).
func (s *Server) checkRouter(ctx context.Context, jobID int64) string {
	j, err := s.Store.GetJob(ctx, jobID)
	if err != nil || j.Kind != "mikrotik" {
		return "roteador MikroTik não encontrado"
	}
	if j.ParentID != nil {
		return "o roteador de uma etapa segue os responsáveis pelo agente do job"
	}
	return ""
}

// setAgentNotify grava os responsáveis por um agente: recebem o aviso de offline e o de que voltou, e têm o agente
// nos resumos deles.
func (s *Server) setAgentNotify(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		ChannelIDs []int64 `json:"channel_ids"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	a, err := s.Store.AgentByID(ctx, id)
	if err != nil {
		writeErr(w, 404, "agente não encontrado")
		return
	}
	ids, msg := s.checkChannels(ctx, cu.Scope, func(c store.Channel) bool { return channelFits(c, a.TeamID) }, in.ChannelIDs, false, "Responsáveis pelo agente")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if !cu.Scope.All { // os responsáveis que a pessoa não vê (do administrador) continuam (0.0.90)
		all, err := s.Store.AllAgentNotify(ctx)
		if err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
		ids = append(ids, s.hiddenChannels(ctx, cu.Scope, all[id])...)
	}
	if _, err := notify.EnsureCarrier(ctx, s.Store, "offline"); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.Store.SetAgentNotify(ctx, id, ids); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "agent.notify", fmt.Sprintf("%s: %d responsável(is)", a.Name, len(ids)), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"channel_ids": s.visibleChannelIDs(ctx, cu.Scope, ids)})
}

// setRouterNotify grava os responsáveis por um roteador MikroTik com backup individual.
func (s *Server) setRouterNotify(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		ChannelIDs []int64 `json:"channel_ids"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if msg := s.checkRouter(ctx, id); msg != "" {
		writeErr(w, 404, msg)
		return
	}
	team := s.jobTeam(ctx, id)
	ids, msg := s.checkChannels(ctx, cu.Scope, func(c store.Channel) bool { return channelFits(c, team) }, in.ChannelIDs, false, "Responsáveis pelo roteador")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if !cu.Scope.All { // os responsáveis que a pessoa não vê continuam (0.0.90)
		all, err := s.Store.AllRouterNotify(ctx)
		if err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
		ids = append(ids, s.hiddenChannels(ctx, cu.Scope, all[id])...)
	}
	if err := s.Store.SetRouterNotify(ctx, id, ids); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	j, _ := s.Store.GetJob(ctx, id)
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "job.owners", fmt.Sprintf("%s: %d responsável(is)", j.Name, len(ids)), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"channel_ids": s.visibleChannelIDs(ctx, cu.Scope, ids)})
}
