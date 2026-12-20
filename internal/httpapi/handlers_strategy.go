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
}

type strategy struct {
	Summaries []summaryIn `json:"summaries"`
}

// strategyView é a tela dos resumos: os resumos e, de cada destinatário, do que é responsável e em quantos dos jobs
// dele recebe também o aviso de sucesso (para o aviso de mensagens em dobro).
type strategyView struct {
	Summaries []summaryIn        `json:"summaries"`
	Agents    map[string][]int64 `json:"agents"`  // destinatário → agentes de que é responsável
	Routers   map[string][]int64 `json:"routers"` // destinatário → roteadores (jobs MikroTik individuais)
	OKJobs    map[string][]int64 `json:"ok_jobs"` // destinatário → jobs dele em que recebe o aviso de sucesso
}

// summaryRuleName é o nome (único) da regra de um resumo.
func summaryRuleName(name string) string { return "Resumo consolidado: " + name }

func (s *Server) loadStrategy(ctx context.Context) (strategy, error) {
	st := strategy{Summaries: []summaryIn{}}
	sums, err := s.Store.ManagedRules(ctx, "summary")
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
			ChannelIDs: r.ChannelIDs, OnlyProblems: p.OnlyProblems, AttachPDF: p.AttachPDF, AttachLogs: p.AttachLogs, WaitMinutes: p.WaitMin})
	}
	return st, nil
}

func (s *Server) strategyView(ctx context.Context) (strategyView, error) {
	st, err := s.loadStrategy(ctx)
	v := strategyView{Summaries: st.Summaries, Agents: map[string][]int64{}, Routers: map[string][]int64{}, OKJobs: map[string][]int64{}}
	if err != nil {
		return v, err
	}
	agentsOf, routersOf, err := s.Store.Responsibilities(ctx)
	if err != nil {
		return v, err
	}
	key := func(id int64) string { return strconv.FormatInt(id, 10) }
	for c, ids := range agentsOf {
		v.Agents[key(c)] = ids
	}
	for c, ids := range routersOf {
		v.Routers[key(c)] = ids
	}
	scope, err := s.ownedJobs(ctx)
	if err != nil {
		return v, err
	}
	recs, err := s.Store.AllJobRecipients(ctx)
	if err != nil {
		return v, err
	}
	for _, rc := range recs {
		if hasEvent(rc.Events, "ok") && scope[rc.ChannelID][rc.JobID] {
			v.OKJobs[key(rc.ChannelID)] = append(v.OKJobs[key(rc.ChannelID)], rc.JobID)
		}
	}
	return v, nil
}

func hasEvent(ev []string, e string) bool {
	for _, x := range ev {
		if x == e {
			return true
		}
	}
	return false
}

// ownedJobs devolve, de cada destinatário, os jobs (principais) que entram no resumo dele: os dos agentes de que é
// responsável (menos os MikroTik individuais) e os roteadores dele.
func (s *Server) ownedJobs(ctx context.Context) (map[int64]map[int64]bool, error) {
	agentsOf, routersOf, err := s.Store.Responsibilities(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := s.Store.ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[int64]bool{}
	for c := range agentsOf {
		out[c] = map[int64]bool{}
	}
	for c := range routersOf {
		if out[c] == nil {
			out[c] = map[int64]bool{}
		}
	}
	for c, set := range out {
		p := store.RuleParams{AgentIDs: agentsOf[c], RouterJobIDs: routersOf[c]}
		for _, j := range store.TopLevel(jobs) {
			if p.Covers(j.AgentID, j.ID, store.CoverKind(j)) {
				set[j.ID] = true
			}
		}
	}
	return out, nil
}

func (s *Server) getStrategy(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	v, err := s.strategyView(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, v)
}

var strategyEvents = map[string]bool{"failed": true, "warning": true, "ok": true}

// checkChannels confere as listas escolhidas (existem e sem repetição).
func (s *Server) checkChannels(ctx context.Context, ids []int64, needOne bool, what string) ([]int64, string) {
	chans, err := s.Store.ListChannels(ctx)
	if err != nil {
		return nil, "erro interno"
	}
	ok := map[int64]bool{}
	for _, c := range chans {
		ok[c.ID] = true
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
	names := map[string]bool{}
	for i := range in.Summaries {
		if msg := s.checkSummary(ctx, &in.Summaries[i], names); msg != "" {
			writeErr(w, 400, msg)
			return
		}
	}
	if msg, err := s.saveSummaries(ctx, in.Summaries); err != nil {
		writeErr(w, 500, "erro interno")
		return
	} else if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "notify.strategy", strategySummary(in), s.clientIP(r))
	v, _ := s.strategyView(ctx)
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
	if err != nil || rule.Managed != "summary" {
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
func (s *Server) checkSummary(ctx context.Context, sm *summaryIn, names map[string]bool) string {
	sm.Name = strings.TrimSpace(sm.Name)
	if sm.Name == "" {
		return "Resumo: dê um nome a cada resumo (por exemplo, \"Diário\" ou \"Semanal da diretoria\")"
	}
	if len([]rune(sm.Name)) > 80 {
		return "Resumo: o nome vai até 80 caracteres"
	}
	if k := strings.ToLower(sm.Name); names[k] {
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
	if sm.ChannelIDs, msg = s.checkChannels(ctx, sm.ChannelIDs, sm.Enabled, what); msg != "" {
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
func (s *Server) saveSummaries(ctx context.Context, in []summaryIn) (string, error) {
	old, err := s.Store.ManagedRules(ctx, "summary")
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
		r := &store.Rule{ID: sm.ID, Name: summaryRuleName(sm.Name), Event: "daily_report", Managed: "summary", Enabled: sm.Enabled, JobIDs: []int64{}, ChannelIDs: sm.ChannelIDs,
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

// onlyProblems tira o aviso de sucesso de um destinatário nos jobs que entram no resumo dele (o sucesso já vem no
// resumo): "Deixar só falhas e avisos". Quem ficaria sem nenhum evento sai do job.
func (s *Server) onlyProblems(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	ctx := r.Context()
	ch, err := s.Store.GetChannel(ctx, id)
	if err != nil {
		writeErr(w, 404, "destinatário não encontrado")
		return
	}
	scope, err := s.ownedJobs(ctx)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	n := 0
	for jid := range scope[id] {
		al, err := s.Store.GetJobAlerts(ctx, jid)
		if err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
		changed := false
		for i, rc := range al.Recipients {
			if rc.ChannelID == id && hasEvent(rc.Events, "ok") {
				al.Recipients[i].Events = store.NormEvents(rc.Events, []string{"failed", "warning"})
				changed = true
			}
		}
		if !changed {
			continue
		}
		if err := s.Store.SetJobAlerts(ctx, jid, al); err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
		n++
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "notify.only_problems", fmt.Sprintf("%s: %d job(s)", ch.Name, n), s.clientIP(r))
	writeJSON(w, 200, map[string]int{"jobs": n})
}

// ------------------------------------------------------------------ aviso de cada job

func (s *Server) getJobNotify(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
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
	if _, msg := s.checkChannels(ctx, ids, false, "Avisos do job"); msg != "" {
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
	al := store.JobAlerts{Recipients: in.Recipients, AttachPDF: in.AttachPDF, AttachLogs: in.AttachLogs}
	for _, j := range targets {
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

// listAgentNotify devolve os responsáveis por cada agente e por cada roteador (só os que têm algum).
func (s *Server) listAgentNotify(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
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
		agents[strconv.FormatInt(id, 10)] = ids
	}
	for id, ids := range rn {
		routers[strconv.FormatInt(id, 10)] = ids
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
	for _, aid := range in.AgentIDs {
		if _, err := s.Store.AgentByID(ctx, aid); err != nil {
			writeErr(w, 400, "agente não encontrado")
			return
		}
	}
	for _, jid := range in.RouterJobIDs {
		if msg := s.checkRouter(ctx, jid); msg != "" {
			writeErr(w, 400, msg)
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
	ids, msg := s.checkChannels(ctx, in.ChannelIDs, false, "Responsáveis pelo agente")
	if msg != "" {
		writeErr(w, 400, msg)
		return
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
	writeJSON(w, 200, map[string]any{"channel_ids": ids})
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
	ids, msg := s.checkChannels(ctx, in.ChannelIDs, false, "Responsáveis pelo roteador")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if err := s.Store.SetRouterNotify(ctx, id, ids); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	j, _ := s.Store.GetJob(ctx, id)
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "job.owners", fmt.Sprintf("%s: %d responsável(is)", j.Name, len(ids)), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"channel_ids": ids})
}
