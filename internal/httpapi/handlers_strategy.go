package httpapi

// Estratégia de notificação (Notificações › Estratégia): a cada job, resumo consolidado e agente offline, cada um com as
// listas de destinatários (e-mail e/ou Telegram). Por baixo, são três regras "gerenciadas" do motor de notificações.
// Cada job pode seguir a estratégia, ter a sua própria ou não avisar.

import (
	"context"
	"fmt"
	"net/http"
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
	PerJob  perJobIn  `json:"per_job"`
	Summary summaryIn `json:"summary"`
	Offline offlineIn `json:"offline"`
}

var strategyNames = map[string]string{"job": "Estratégia: a cada job", "summary": "Estratégia: resumo consolidado", "offline": "Estratégia: agente offline"}

// defaultStrategy é o ponto de partida (tudo desligado, com valores sugeridos).
func defaultStrategy() strategy {
	return strategy{
		PerJob:  perJobIn{Events: []string{"failed"}, ChannelIDs: []int64{}, AttachPDF: true, AttachLogs: true},
		Summary: summaryIn{Times: []string{"07:00"}, Timezone: "America/Sao_Paulo", ChannelIDs: []int64{}, AttachPDF: true, AttachLogs: true, WaitMinutes: 30},
		Offline: offlineIn{Minutes: 15, ChannelIDs: []int64{}},
	}
}

func (s *Server) loadStrategy(ctx context.Context) (strategy, error) {
	st := defaultStrategy()
	for _, k := range []string{"job", "summary", "offline"} {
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
		case "summary":
			times := p.Times
			if len(times) == 0 && p.Time != "" {
				times = []string{p.Time}
			}
			st.Summary = summaryIn{Enabled: r.Enabled, Times: nonNil(times), Timezone: p.Timezone, ChannelIDs: r.ChannelIDs, OnlyProblems: p.OnlyProblems, AttachPDF: p.AttachPDF, AttachLogs: p.AttachLogs, WaitMinutes: p.WaitMin}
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
	// resumo
	sm := &in.Summary
	seen := map[string]bool{}
	var times []string
	for _, t := range sm.Times {
		t = strings.TrimSpace(t)
		if !timeRE.MatchString(t) {
			writeErr(w, 400, "Resumo: horário inválido (use HH:MM)")
			return
		}
		if !seen[t] {
			seen[t] = true
			times = append(times, t)
		}
	}
	sort.Strings(times)
	if len(times) > 6 {
		writeErr(w, 400, "Resumo: no máximo 6 horários por dia")
		return
	}
	if sm.Enabled && len(times) == 0 {
		writeErr(w, 400, "Resumo: escolha pelo menos um horário")
		return
	}
	sm.Times = nonNil(times)
	if sm.Timezone == "" {
		sm.Timezone = "America/Sao_Paulo"
	}
	if _, err := time.LoadLocation(sm.Timezone); err != nil {
		writeErr(w, 400, "Resumo: fuso horário inválido")
		return
	}
	if sm.WaitMinutes < 0 || sm.WaitMinutes > 240 {
		writeErr(w, 400, "Resumo: a espera pelos jobs em andamento vai de 0 a 240 minutos")
		return
	}
	if sm.ChannelIDs, msg = s.checkChannels(ctx, sm.ChannelIDs, sm.Enabled, "Resumo"); msg != "" {
		writeErr(w, 400, msg)
		return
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
		"job":     {Event: "run_any", Enabled: in.PerJob.Enabled, ChannelIDs: in.PerJob.ChannelIDs, Params: store.RuleParams{Events: in.PerJob.Events, AttachPDF: in.PerJob.AttachPDF, AttachLogs: in.PerJob.AttachLogs, Timezone: sm.Timezone}},
		"summary": {Event: "daily_report", Enabled: sm.Enabled, ChannelIDs: sm.ChannelIDs, Params: store.RuleParams{Times: sm.Times, Timezone: sm.Timezone, OnlyProblems: sm.OnlyProblems, AttachPDF: sm.AttachPDF, AttachLogs: sm.AttachLogs, WaitMin: sm.WaitMinutes}},
		"offline": {Event: "agent_offline", Enabled: of.Enabled, ChannelIDs: of.ChannelIDs, Params: store.RuleParams{OfflineMin: of.Minutes, Timezone: sm.Timezone}},
	}
	for _, k := range []string{"job", "summary", "offline"} {
		if err := s.upsertManaged(ctx, k, rules[k]); err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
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
	return "a cada job: " + on(in.PerJob.Enabled) + " (" + strings.Join(in.PerJob.Events, ",") + ") · resumo: " + on(in.Summary.Enabled) + " (" + strings.Join(in.Summary.Times, ",") + ") · offline: " + on(in.Offline.Enabled)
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
		"job":     {Event: "run_any", ChannelIDs: []int64{}, Params: store.RuleParams{Events: d.PerJob.Events, AttachPDF: true, AttachLogs: true, Timezone: d.Summary.Timezone}},
		"offline": {Event: "agent_offline", ChannelIDs: []int64{}, Params: store.RuleParams{OfflineMin: d.Offline.Minutes, Timezone: d.Summary.Timezone}},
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

// sendSummaryNow enfileira o resumo agora (com as listas da estratégia).
func (s *Server) sendSummaryNow(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	rule, err := s.Store.ManagedRule(r.Context(), "summary")
	if err != nil || rule == nil || len(rule.ChannelIDs) == 0 {
		writeErr(w, 409, "salve o resumo consolidado com pelo menos uma lista de destinatários primeiro")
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
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.summary_now", "", s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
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
	writeJSON(w, 200, map[string]any{"agents": out})
}

// setAgentNotify grava as listas de destinatários de um agente: elas recebem, além das da estratégia, os avisos a cada
// job dos jobs dele e o aviso de agente offline dele.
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
	ids, msg := s.checkChannels(ctx, in.ChannelIDs, false, "Destinatários do agente")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if err := s.ensureStrategy(ctx); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.Store.SetAgentNotify(ctx, id, ids); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "agent.notify", fmt.Sprintf("%s: %d lista(s)", a.Name, len(ids)), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"channel_ids": ids})
}
