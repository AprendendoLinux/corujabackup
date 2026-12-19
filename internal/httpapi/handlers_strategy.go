package httpapi

// Estratégia de notificação (Notificações › Estratégia): a cada job, resumo consolidado e agente offline, cada um com as
// listas de destinatários (e-mail e/ou Telegram). Por baixo, são três regras "gerenciadas" do motor de notificações.
// Cada job pode seguir a estratégia, ter a sua própria ou não avisar.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

type perJobIn struct {
	Enabled    bool     `json:"enabled"`
	Events     []string `json:"events"`
	ChannelIDs []int64  `json:"channel_ids"`
	AttachPDF  bool     `json:"attach_pdf"`
	AttachLogs bool     `json:"attach_logs"`
}

type summaryIn struct {
	ID           int64    `json:"id"` // 0 = novo
	Name         string   `json:"name"`
	AgentIDs     []int64  `json:"agent_ids"`      // servidores (vazio, com os roteadores também vazios = todos)
	RouterJobIDs []int64  `json:"router_job_ids"` // roteadores MikroTik (jobs)
	Enabled      bool     `json:"enabled"`
	Times        []string `json:"times"`
	Timezone     string   `json:"timezone"`
	ChannelIDs   []int64  `json:"channel_ids"`
	OnlyProblems bool     `json:"only_problems"`
	AttachPDF    bool     `json:"attach_pdf"`
	AttachLogs   bool     `json:"attach_logs"`
	WaitMinutes  int      `json:"wait_minutes"`
}

type offlineIn struct {
	Enabled    bool    `json:"enabled"`
	Minutes    int     `json:"minutes"`
	ChannelIDs []int64 `json:"channel_ids"`
}

type strategy struct {
	PerJob    perJobIn    `json:"per_job"`
	Summaries []summaryIn `json:"summaries"` // resumos consolidados (0.0.68: vários, cada um com os seus servidores)
	Offline   offlineIn   `json:"offline"`
}

var strategyNames = map[string]string{"job": "Estratégia: a cada job", "summary": "Estratégia: resumo consolidado", "offline": "Estratégia: agente offline"}

// summaryRuleName é o nome (único) da regra de um resumo.
func summaryRuleName(name string) string { return "Resumo consolidado: " + name }

// defaultStrategy é o ponto de partida (tudo desligado, com valores sugeridos).
func defaultStrategy() strategy {
	return strategy{
		PerJob:    perJobIn{Events: []string{"failed"}, ChannelIDs: []int64{}, AttachPDF: true, AttachLogs: true},
		Summaries: []summaryIn{},
		Offline:   offlineIn{Minutes: 15, ChannelIDs: []int64{}},
	}
}

func (s *Server) loadStrategy(ctx context.Context) (strategy, error) {
	st := defaultStrategy()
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
		st.Summaries = append(st.Summaries, summaryIn{ID: r.ID, Name: name, AgentIDs: uniqIDs(p.AgentIDs), RouterJobIDs: uniqIDs(p.RouterJobIDs), Enabled: r.Enabled, Times: nonNil(times), Timezone: p.Timezone,
			ChannelIDs: r.ChannelIDs, OnlyProblems: p.OnlyProblems, AttachPDF: p.AttachPDF, AttachLogs: p.AttachLogs, WaitMinutes: p.WaitMin})
	}
	for _, k := range []string{"job", "offline"} {
		r, err := s.Store.ManagedRule(ctx, k)
		if err != nil {
			return st, err
		}
		if r == nil {
			continue
		}
		p := r.Params
		switch k {
		case "job":
			st.PerJob = perJobIn{Enabled: r.Enabled, Events: nonNil(p.Events), ChannelIDs: r.ChannelIDs, AttachPDF: p.AttachPDF, AttachLogs: p.AttachLogs}
		case "offline":
			st.Offline = offlineIn{Enabled: r.Enabled, Minutes: p.OfflineMin, ChannelIDs: r.ChannelIDs}
		}
	}
	return st, nil
}

func (s *Server) getStrategy(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	st, err := s.loadStrategy(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, st)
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
			return nil, what + ": lista de destinatários não encontrada"
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if needOne && len(out) == 0 {
		return nil, what + ": escolha pelo menos uma lista de destinatários (e-mail ou Telegram)"
	}
	return out, ""
}

func checkEvents(ev []string, what string) ([]string, string) {
	out := []string{}
	seen := map[string]bool{}
	for _, e := range ev {
		if !strategyEvents[e] {
			return nil, what + ": evento inválido"
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out, ""
}

func (s *Server) saveStrategy(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in strategy
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var msg string
	// a cada job
	if in.PerJob.Events, msg = checkEvents(in.PerJob.Events, "A cada job"); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if in.PerJob.Enabled && len(in.PerJob.Events) == 0 {
		writeErr(w, 400, "A cada job: escolha quando avisar (falha, aviso e/ou sucesso)")
		return
	}
	if in.PerJob.ChannelIDs, msg = s.checkChannels(ctx, in.PerJob.ChannelIDs, in.PerJob.Enabled, "A cada job"); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	// resumos
	if len(in.Summaries) > 30 {
		writeErr(w, 400, "Resumo: no máximo 30 resumos consolidados")
		return
	}
	names := map[string]bool{}
	tz := "America/Sao_Paulo"
	for i := range in.Summaries {
		if msg = s.checkSummary(ctx, &in.Summaries[i], names); msg != "" {
			writeErr(w, 400, msg)
			return
		}
		if i == 0 {
			tz = in.Summaries[i].Timezone
		}
	}
	// agente offline
	of := &in.Offline
	if of.Minutes == 0 {
		of.Minutes = 15
	}
	if of.Minutes < 5 || of.Minutes > 1440 {
		writeErr(w, 400, "Agente offline: avise depois de 5 a 1440 minutos sem sinal")
		return
	}
	if of.ChannelIDs, msg = s.checkChannels(ctx, of.ChannelIDs, of.Enabled, "Agente offline"); msg != "" {
		writeErr(w, 400, msg)
		return
	}

	rules := map[string]*store.Rule{
		"job":     {Event: "run_any", Enabled: in.PerJob.Enabled, ChannelIDs: in.PerJob.ChannelIDs, Params: store.RuleParams{Events: in.PerJob.Events, AttachPDF: in.PerJob.AttachPDF, AttachLogs: in.PerJob.AttachLogs, Timezone: tz}},
		"offline": {Event: "agent_offline", Enabled: of.Enabled, ChannelIDs: of.ChannelIDs, Params: store.RuleParams{OfflineMin: of.Minutes, Timezone: tz}},
	}
	for _, k := range []string{"job", "offline"} {
		if err := s.upsertManaged(ctx, k, rules[k]); err != nil {
			writeErr(w, 500, "erro interno")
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
	st, _ := s.loadStrategy(ctx)
	writeJSON(w, 200, st)
}

func strategySummary(in strategy) string {
	on := func(b bool) string {
		if b {
			return "ligado"
		}
		return "desligado"
	}
	var sums []string
	for _, x := range in.Summaries {
		sums = append(sums, x.Name+" "+on(x.Enabled)+" ("+strings.Join(x.Times, ",")+")")
	}
	return "a cada job: " + on(in.PerJob.Enabled) + " (" + strings.Join(in.PerJob.Events, ",") + ") · resumos: " + strings.Join(sums, "; ") + " · offline: " + on(in.Offline.Enabled)
}

// upsertManaged grava a regra gerenciada da estratégia (cria na primeira vez).
func (s *Server) upsertManaged(ctx context.Context, kind string, r *store.Rule) error {
	r.Name, r.Managed, r.JobIDs = strategyNames[kind], kind, []int64{}
	old, err := s.Store.ManagedRule(ctx, kind)
	if err != nil {
		return err
	}
	if old == nil {
		_, err = s.Store.CreateRule(ctx, r)
		return err
	}
	r.ID = old.ID
	return s.Store.UpdateRule(ctx, r)
}

// ensureStrategy cria as regras gerenciadas (desligadas) se ainda não existem: o ajuste de um job e os destinatários de
// um agente precisam delas (os eventos, os anexos e o prazo de offline vêm delas).
func (s *Server) ensureStrategy(ctx context.Context) error {
	d := defaultStrategy()
	defaults := map[string]*store.Rule{
		"job":     {Event: "run_any", ChannelIDs: []int64{}, Params: store.RuleParams{Events: d.PerJob.Events, AttachPDF: true, AttachLogs: true, Timezone: "America/Sao_Paulo"}},
		"offline": {Event: "agent_offline", ChannelIDs: []int64{}, Params: store.RuleParams{OfflineMin: d.Offline.Minutes, Timezone: "America/Sao_Paulo"}},
	}
	for _, k := range []string{"job", "offline"} {
		r, err := s.Store.ManagedRule(ctx, k)
		if err != nil {
			return err
		}
		if r == nil {
			if err := s.upsertManaged(ctx, k, defaults[k]); err != nil {
				return err
			}
		}
	}
	return nil
}

// sendSummaryNow enfileira um resumo agora (com as listas dele).
func (s *Server) sendSummaryNow(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		ID int64 `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	rule, err := s.Store.GetRule(r.Context(), in.ID)
	if err != nil || rule.Managed != "summary" {
		writeErr(w, 404, "resumo não encontrado: salve a estratégia primeiro")
		return
	}
	if len(rule.ChannelIDs) == 0 {
		writeErr(w, 409, "escolha pelo menos uma lista de destinatários para este resumo e salve a estratégia")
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

// checkSummary confere e normaliza um resumo (nome único, horários, fuso, espera, servidores, roteadores e listas).
func (s *Server) checkSummary(ctx context.Context, sm *summaryIn, names map[string]bool) string {
	sm.Name = strings.TrimSpace(sm.Name)
	if sm.Name == "" {
		return "Resumo: dê um nome a cada resumo (por exemplo, o nome do cliente)"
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
	if sm.Enabled && len(times) == 0 {
		return what + ": escolha pelo menos um horário"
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
	agents, err := s.Store.ListAgents(ctx)
	if err != nil {
		return "erro interno"
	}
	okAgent := map[int64]bool{}
	for _, a := range agents {
		okAgent[a.ID] = true
	}
	sm.AgentIDs = uniqIDs(sm.AgentIDs)
	for _, id := range sm.AgentIDs {
		if !okAgent[id] {
			return what + ": servidor não encontrado"
		}
	}
	sm.RouterJobIDs = uniqIDs(sm.RouterJobIDs)
	for _, id := range sm.RouterJobIDs {
		j, err := s.Store.GetJob(ctx, id)
		if err != nil || j.Kind != "mikrotik" {
			return what + ": roteador MikroTik não encontrado"
		}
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
				AgentIDs: sm.AgentIDs, RouterJobIDs: sm.RouterJobIDs, Label: sm.Name}}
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

// ------------------------------------------------------------------ ajuste por job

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
	n, err := s.Store.GetJobNotify(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, n)
}

func (s *Server) setJobNotify(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	var in store.JobNotify
	if !decode(w, r, &in) {
		return
	}
	job, err := s.Store.GetJob(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "job não encontrado")
		return
	}
	if job.ParentID != nil {
		writeErr(w, 409, "as etapas avisam junto com o job principal")
		return
	}
	switch in.Mode {
	case "default", "off":
		in.Events, in.ChannelIDs = []string{}, []int64{}
	case "custom":
		var msg string
		if in.Events, msg = checkEvents(in.Events, "Notificação do job"); msg != "" {
			writeErr(w, 400, msg)
			return
		}
		if len(in.Events) == 0 {
			writeErr(w, 400, "escolha quando avisar (falha, aviso e/ou sucesso)")
			return
		}
		if in.ChannelIDs, msg = s.checkChannels(r.Context(), in.ChannelIDs, true, "Notificação do job"); msg != "" {
			writeErr(w, 400, msg)
			return
		}
		if err := s.ensureStrategy(r.Context()); err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
	default:
		writeErr(w, 400, "modo inválido (default, custom ou off)")
		return
	}
	if err := s.Store.SetJobNotify(r.Context(), id, in); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "job.notify", job.Name+" → "+in.Mode, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ------------------------------------------------------------------ destinatários por agente (0.0.52)

// listAgentNotify devolve as listas de destinatários de cada agente (só os que têm alguma).
func (s *Server) listAgentNotify(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	m, err := s.Store.AllAgentNotify(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	out := make(map[string][]int64, len(m))
	for id, ids := range m {
		out[strconv.FormatInt(id, 10)] = ids
	}
	links, err := s.Store.AllAgentLinks(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	// strategy_events: os eventos do aviso a cada job da estratégia, que valem para o vínculo que nunca foi editado
	// (events null), junto com o offline
	writeJSON(w, 200, map[string]any{"agents": out, "links": links, "strategy_events": s.strategyJobEvents(r.Context())})
}

// strategyJobEvents devolve os eventos do aviso a cada job da estratégia (failed, warning, ok).
func (s *Server) strategyJobEvents(ctx context.Context) []string {
	rules, _ := s.Store.ListRules(ctx)
	for _, r := range rules {
		if r.Managed == "job" {
			return append([]string{}, r.Params.Events...)
		}
	}
	return []string{"failed"}
}

// checkLinkEvents confere o que um vínculo recebe: pelo menos um entre offline, failed, warning e ok.
func checkLinkEvents(ev []string) ([]string, string) {
	if ev == nil {
		return nil, "" // segue a estratégia
	}
	want := map[string]bool{}
	for _, x := range ev {
		if !slices.Contains(store.AgentEvents, x) {
			return nil, "evento inválido: " + x
		}
		want[x] = true
	}
	out := []string{}
	for _, x := range store.AgentEvents { // ordem fixa, sem repetidos
		if want[x] {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return nil, "escolha o que o destinatário recebe: offline, falhas, avisos e/ou sucessos"
	}
	return out, ""
}

// putChannelAgents grava de quais agentes um destinatário é responsável e o que recebe de cada um (0.0.84).
func (s *Server) putChannelAgents(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		Links []store.AgentLink `json:"links"`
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
	for i, l := range in.Links {
		if _, err := s.Store.AgentByID(ctx, l.AgentID); err != nil {
			writeErr(w, 400, "agente não encontrado")
			return
		}
		ev, msg := checkLinkEvents(l.Events)
		if msg != "" {
			writeErr(w, 400, msg)
			return
		}
		in.Links[i].Events = ev
	}
	if err := s.ensureStrategy(ctx); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.Store.SetChannelLinks(ctx, id, in.Links); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "notify.channel_agents", fmt.Sprintf("%s: %d agente(s)", ch.Name, len(in.Links)), s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// setAgentNotify grava as listas de destinatários de um agente: elas recebem, além das da estratégia, os avisos a cada
// job dos jobs dele e o aviso de agente offline dele.
func (s *Server) setAgentNotify(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		ChannelIDs []int64           `json:"channel_ids"`
		Links      []store.AgentLink `json:"links"` // 0.0.84: com o que cada destinatário recebe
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
	if in.Links != nil {
		in.ChannelIDs = in.ChannelIDs[:0]
		for _, l := range in.Links {
			in.ChannelIDs = append(in.ChannelIDs, l.ChannelID)
		}
	}
	ids, msg := s.checkChannels(ctx, in.ChannelIDs, false, "Destinatários do agente")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	for i, l := range in.Links {
		ev, msg := checkLinkEvents(l.Events)
		if msg != "" {
			writeErr(w, 400, msg)
			return
		}
		in.Links[i].Events = ev
	}
	if err := s.ensureStrategy(ctx); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if in.Links != nil {
		err = s.Store.SetAgentLinks(ctx, id, in.Links)
	} else {
		err = s.Store.SetAgentNotify(ctx, id, ids)
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "agent.notify", fmt.Sprintf("%s: %d lista(s)", a.Name, len(ids)), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"channel_ids": ids})
}
