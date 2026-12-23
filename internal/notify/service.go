package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/report"
	"github.com/AprendendoLinux/corujabackup/internal/sched"
	"github.com/AprendendoLinux/corujabackup/internal/secrets"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const (
	DefaultTZ         = "America/Sao_Paulo"
	keyBackSince      = "notify.back_since" // desde quando (unix) os avisos de offline pedem o "voltou" (0.0.85)
	maxAttempts       = 5
	dailyLateWindow   = 6 * time.Hour
	defaultOfflineMin = 15
)

var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute}

type Service struct {
	Store    *store.Store
	Box      *secrets.Box
	Telegram Telegram
	Now      func() time.Time
	Log      *slog.Logger

	lastSched time.Time
}

func New(st *store.Store, box *secrets.Box) *Service {
	return &Service{Store: st, Box: box, Now: time.Now, Log: slog.Default()}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---------------------------------------------------------------- eventos

func eventFor(status string) string {
	switch status {
	case "failed", "missed":
		return "run_failed"
	case "warning":
		return "run_warning"
	case "ok":
		return "run_ok"
	}
	return ""
}

func contains(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// statusClass agrupa o estado de uma execução nos eventos da estratégia: failed (falhou ou perdido), warning, ok.
func statusClass(status string) string {
	switch status {
	case "failed", "missed":
		return "failed"
	case "warning", "ok":
		return status
	}
	return ""
}

func hasStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// OnRunFinished enfileira as notificações de uma execução que acabou de terminar. As etapas de um job com várias
// etapas não avisam sozinhas: quem avisa é a execução do job principal, que já traz o resultado de todas.
func (s *Service) OnRunFinished(ctx context.Context, runID int64) {
	run, err := s.Store.GetRun(ctx, runID)
	if err != nil || run.GroupUID != "" {
		return
	}
	ev, class := eventFor(run.Status), statusClass(run.Status)
	if ev == "" {
		return
	}
	rules, err := s.Store.ListRules(ctx)
	if err != nil {
		return
	}
	now := s.now()
	ref := strconv.FormatInt(run.ID, 10)
	enqueue := func(ruleID int64, chans []int64) {
		for _, cid := range chans {
			if _, err := s.Store.Enqueue(ctx, ruleID, cid, "run", ref, now); err != nil {
				s.Log.Warn("não foi possível enfileirar a notificação", "erro", err.Error())
			}
		}
	}
	for _, r := range rules {
		// as regras gerenciadas não entram aqui: o aviso de cada job vem dos destinatários do próprio job (abaixo)
		if r.Managed != "" || !r.Enabled || r.Event != ev || (len(r.JobIDs) > 0 && !contains(r.JobIDs, run.JobID)) {
			continue
		}
		enqueue(r.ID, r.ChannelIDs)
	}
	// aviso de cada job (0.0.85): só quem está nos destinatários do job, cada um com os próprios eventos
	al, err := s.Store.GetJobAlerts(ctx, run.JobID)
	if err != nil {
		return
	}
	var chans []int64
	for _, rc := range al.Recipients {
		if hasStr(rc.Events, class) {
			chans = append(chans, rc.ChannelID)
		}
	}
	if len(chans) == 0 {
		return
	}
	jr, err := EnsureCarrier(ctx, s.Store, "job")
	if err != nil {
		s.Log.Warn("não foi possível enfileirar a notificação", "erro", err.Error())
		return
	}
	enqueue(jr.ID, chans)
}

func (s *Service) locOf(name string) *time.Location {
	if l, err := time.LoadLocation(name); err == nil && name != "" {
		return l
	}
	l, _ := time.LoadLocation(DefaultTZ)
	if l == nil {
		return time.UTC
	}
	return l
}

// scheduleChecks enfileira os relatórios diários cujo horário chegou e os alertas de agente offline.
func (s *Service) scheduleChecks(ctx context.Context, now time.Time) {
	rules, err := s.Store.ListRules(ctx)
	if err != nil {
		return
	}
	var agents []store.Agent
	for _, r := range rules {
		if r.Managed == "offline" {
			// agente offline da estratégia: as listas da estratégia (se ligado) e as de cada agente (0.0.52), com o prazo
			// escolhido na estratégia
			s.offlineChecks(ctx, r, now, &agents)
			continue
		}
		if !r.Enabled || len(r.ChannelIDs) == 0 {
			continue
		}
		switch r.Event {
		case "daily_report":
			if r.Managed == "summary" {
				s.summaryChecks(ctx, r, now) // resumo de cada responsável (0.0.85)
				continue
			}
			loc := s.locOf(r.Params.Timezone)
			ln := now.In(loc)
			for _, slot := range slots(r.Params, ln, loc) {
				if ln.Before(slot) || ln.Sub(slot) > dailyLateWindow {
					continue
				}
				ref := slot.Format("2006-01-02")
				if len(r.Params.Times) > 0 {
					ref = slot.Format("2006-01-02 15:04")
				}
				// esperar os jobs do ciclo que ainda estão rodando (até o limite escolhido)
				if w := time.Duration(r.Params.WaitMin) * time.Minute; w > 0 && ln.Sub(slot) < w {
					if s.busyRuns(ctx, cycleStart(r.Params, slot, loc), slot, r.Params) > 0 {
						continue
					}
				}
				for _, cid := range r.ChannelIDs {
					_, _ = s.Store.Enqueue(ctx, r.ID, cid, "daily", ref, now)
				}
			}
		case "agent_offline":
			if agents == nil {
				agents, _ = s.Store.ListAgents(ctx)
			}
			limit := r.Params.OfflineMin
			if limit <= 0 {
				limit = defaultOfflineMin
			}
			for _, a := range agents {
				if a.RevokedAt != nil || a.LastSeenAt == nil || !a.AlertsOffline() || now.Sub(*a.LastSeenAt) < time.Duration(limit)*time.Minute {
					continue
				}
				for _, cid := range r.ChannelIDs {
					_, _ = s.Store.Enqueue(ctx, r.ID, cid, "offline", fmt.Sprintf("%d:%d", a.ID, a.LastSeenAt.Unix()), now)
				}
			}
		}
	}
}

// offlineChecks enfileira o aviso de agente offline para os responsáveis por ele (0.0.85: o prazo é fixo, 15 min) e o
// aviso de que voltou para quem recebeu o de offline.
func (s *Service) offlineChecks(ctx context.Context, r store.Rule, now time.Time, agents *[]store.Agent) {
	links, err := s.Store.AllAgentLinks(ctx)
	if err != nil {
		return
	}
	perAgent := map[int64][]int64{}
	for _, l := range links {
		perAgent[l.AgentID] = append(perAgent[l.AgentID], l.ChannelID)
	}
	if *agents == nil {
		*agents, _ = s.Store.ListAgents(ctx)
	}
	for _, a := range *agents {
		// sem aviso (0.0.70): servidor desligado de propósito ou pausado (em manutenção)
		if a.RevokedAt != nil || a.LastSeenAt == nil || !a.AlertsOffline() || now.Sub(*a.LastSeenAt) < defaultOfflineMin*time.Minute {
			continue
		}
		ref := fmt.Sprintf("%d:%d", a.ID, a.LastSeenAt.Unix())
		for _, cid := range perAgent[a.ID] {
			_, _ = s.Store.Enqueue(ctx, r.ID, cid, "offline", ref, now)
		}
	}
	s.backChecks(ctx, r, now, *agents)
}

// backChecks enfileira o "agente voltou" (0.0.85) para quem recebeu o último aviso de offline de um agente que já voltou
// a dar sinal. Olha só os avisos dos últimos 3 dias (e nenhum de antes da 0.0.85).
func (s *Service) backChecks(ctx context.Context, r store.Rule, now time.Time, agents []store.Agent) {
	since := now.Add(-72 * time.Hour)
	if v, err := s.Store.GetSettings(ctx, keyBackSince); err == nil {
		if n, err := strconv.ParseInt(v[keyBackSince], 10, 64); err == nil && time.Unix(n, 0).After(since) {
			since = time.Unix(n, 0)
		}
	}
	sent, err := s.Store.SentSince(ctx, r.ID, "offline", since)
	if err != nil || len(sent) == 0 {
		return
	}
	type last struct {
		ref string
		ts  int64
	}
	latest := map[[2]int64]last{} // (agente, destinatário) → o último aviso de offline
	for _, x := range sent {
		aid, ts, ok := parseAgentRef(x.Ref)
		if !ok {
			continue
		}
		k := [2]int64{aid, x.ChannelID}
		if ts >= latest[k].ts {
			latest[k] = last{x.Ref, ts}
		}
	}
	byID := map[int64]store.Agent{}
	for _, a := range agents {
		byID[a.ID] = a
	}
	for k, l := range latest {
		a, ok := byID[k[0]]
		if !ok || a.RevokedAt != nil || a.LastSeenAt == nil || now.Sub(*a.LastSeenAt) > onlineWindow || a.LastSeenAt.Unix() <= l.ts {
			continue
		}
		_, _ = s.Store.Enqueue(ctx, r.ID, k[1], "back", l.ref, now)
	}
}

// parseAgentRef lê a referência "agente:último sinal" dos avisos de offline.
func parseAgentRef(ref string) (int64, int64, bool) {
	a, b, ok := strings.Cut(ref, ":")
	if !ok {
		return 0, 0, false
	}
	aid, err1 := strconv.ParseInt(a, 10, 64)
	ts, err2 := strconv.ParseInt(b, 10, 64)
	return aid, ts, err1 == nil && err2 == nil
}

// summaryChecks enfileira o resumo (diário, semanal ou mensal) para cada destinatário dele que seja responsável por
// algum agente ou roteador: cada um recebe o próprio resumo, só com o que é dele.
func (s *Service) summaryChecks(ctx context.Context, r store.Rule, now time.Time) {
	if !r.Enabled || len(r.ChannelIDs) == 0 {
		return
	}
	loc := s.locOf(r.Params.Timezone)
	ln := now.In(loc)
	var agentsOf, routersOf map[int64][]int64
	for _, slot := range summarySlots(r.Params, ln, loc) {
		if ln.Before(slot) || ln.Sub(slot) > dailyLateWindow {
			continue
		}
		ref := slot.Format("2006-01-02")
		if len(r.Params.Times) > 0 {
			ref = slot.Format("2006-01-02 15:04")
		}
		if agentsOf == nil {
			var err error
			if agentsOf, routersOf, err = s.Store.Responsibilities(ctx); err != nil {
				return
			}
		}
		for _, cid := range r.ChannelIDs {
			p := scopeFor(r.Params, agentsOf[cid], routersOf[cid])
			if !p.Scoped() {
				continue // não é responsável por nada: não recebe
			}
			// esperar os jobs do ciclo que ainda estão rodando (até o limite escolhido)
			if w := time.Duration(r.Params.WaitMin) * time.Minute; w > 0 && ln.Sub(slot) < w {
				if s.busyRuns(ctx, cycleStart(r.Params, slot, loc), slot, p) > 0 {
					continue
				}
			}
			_, _ = s.Store.Enqueue(ctx, r.ID, cid, "daily", ref, now)
		}
	}
}

// scopeFor é o resumo restrito ao que um destinatário é responsável (os agentes e os roteadores dele).
func scopeFor(p store.RuleParams, agents, routers []int64) store.RuleParams {
	p.AgentIDs, p.RouterJobIDs = append([]int64{}, agents...), append([]int64{}, routers...)
	return p
}

// scopeOf é o scopeFor de um destinatário, lido do banco.
func (s *Service) scopeOf(ctx context.Context, p store.RuleParams, channelID int64) (store.RuleParams, error) {
	agentsOf, routersOf, err := s.Store.Responsibilities(ctx)
	if err != nil {
		return p, err
	}
	return scopeFor(p, agentsOf[channelID], routersOf[channelID]), nil
}

// slots devolve os horários do resumo no dia de "ln" (e no dia anterior, para o atraso que atravessa a meia-noite).
func slots(p store.RuleParams, ln time.Time, loc *time.Location) []time.Time {
	times := p.Times
	if len(times) == 0 {
		times = []string{p.Time}
	}
	var out []time.Time
	for _, d := range []time.Time{ln.AddDate(0, 0, -1), ln} {
		for _, t := range times {
			hh, mm := parseHM(t)
			out = append(out, time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, loc))
		}
	}
	return out
}

// summarySlots são os horários do resumo em "ln" e no dia anterior, conforme a frequência: diário (todos os horários),
// semanal (no dia da semana) ou mensal (no dia do mês ou no último dia), estes dois no primeiro horário.
func summarySlots(p store.RuleParams, ln time.Time, loc *time.Location) []time.Time {
	if p.Freq != "weekly" && p.Freq != "monthly" {
		return slots(p, ln, loc)
	}
	t := p.Time
	if len(p.Times) > 0 {
		t = p.Times[0]
	}
	hh, mm := parseHM(t)
	var out []time.Time
	for _, d := range []time.Time{ln.AddDate(0, 0, -1), ln} {
		if summaryDay(p, d) {
			out = append(out, time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, loc))
		}
	}
	return out
}

// summaryDay diz se o resumo semanal ou mensal sai no dia de "d".
func summaryDay(p store.RuleParams, d time.Time) bool {
	switch p.Freq {
	case "weekly":
		return int(d.Weekday()) == p.Weekday
	case "monthly":
		if p.MonthDay <= 0 {
			return d.AddDate(0, 0, 1).Day() == 1 // último dia do mês
		}
		return d.Day() == p.MonthDay
	}
	return true
}

// cycleStart é o começo do ciclo que termina em "at": no diário, o horário de resumo anterior (24 h antes, com um
// horário só); no semanal, 7 dias antes; no mensal, o envio do mês anterior.
func cycleStart(p store.RuleParams, at time.Time, loc *time.Location) time.Time {
	switch p.Freq {
	case "weekly":
		return at.AddDate(0, 0, -7)
	case "monthly":
		at = at.In(loc)
		if p.MonthDay <= 0 {
			return time.Date(at.Year(), at.Month(), 0, at.Hour(), at.Minute(), 0, 0, loc) // último dia do mês anterior
		}
		return time.Date(at.Year(), at.Month()-1, p.MonthDay, at.Hour(), at.Minute(), 0, 0, loc)
	}
	prev := at.Add(-24 * time.Hour)
	for _, s := range slots(p, at, loc) {
		if s.Before(at) && s.After(prev) {
			prev = s
		}
	}
	return prev
}

func parseHM(s string) (int, int) {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 7, 0
	}
	return h, m
}

// ---------------------------------------------------------------- laço principal

// Run processa a fila a cada 15 s e confere os agendamentos a cada minuto, até ctx terminar.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) Tick(ctx context.Context) {
	now := s.now()
	if now.Sub(s.lastSched) >= 55*time.Second {
		s.lastSched = now
		s.scheduleChecks(ctx, now)
	}
	due, err := s.Store.DuePending(ctx, now, 20)
	if err != nil {
		return
	}
	for _, n := range due {
		s.deliver(ctx, n)
	}
}

func (s *Service) deliver(ctx context.Context, n store.Notification) {
	sctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	subject, note, retry, err := s.send(sctx, n)
	switch {
	case err == nil:
		if note != "" {
			subject += " (" + note + ")"
		}
		_ = s.Store.MarkSent(ctx, n.ID, subject)
	case !retry || n.Attempts+1 >= maxAttempts:
		s.Log.Warn("notificação não enviada", "canal", n.ChannelName, "erro", err.Error())
		_ = s.Store.MarkAttemptFailed(ctx, n.ID, err.Error(), time.Time{})
	default:
		d := retryDelays[min(n.Attempts, len(retryDelays)-1)]
		_ = s.Store.MarkAttemptFailed(ctx, n.ID, err.Error(), s.now().Add(d))
	}
}

// ---------------------------------------------------------------- envio

type message struct {
	subject, text, html, telegram string
	images                        []report.Image // gráficos embutidos no e-mail
	atts                          []Attachment   // anexos do e-mail (PDF, logs)
	pdf                           []byte         // regras antigas: o PDF também vai ao Telegram, como documento
	pdfName                       string
	skip                          string // não enviar (motivo)
}

// send devolve (assunto, observação, vale tentar de novo?, erro).
func (s *Service) send(ctx context.Context, n store.Notification) (string, string, bool, error) {
	if n.ChannelID == nil || n.RuleID == nil {
		return "", "", false, errors.New("canal ou regra removidos")
	}
	ch, err := s.Store.GetChannel(ctx, *n.ChannelID)
	if err != nil {
		return "", "", false, errors.New("canal removido")
	}
	if !ch.Enabled {
		return "", "", false, errors.New("canal desativado")
	}
	rule, err := s.Store.GetRule(ctx, *n.RuleID)
	if err != nil {
		return "", "", false, errors.New("regra removida")
	}
	msg, err := s.compose(ctx, n.Kind, n.Ref, rule, *n.ChannelID)
	if err != nil {
		return "", "", true, err
	}
	if msg.skip != "" {
		return "sem envio", msg.skip, false, nil
	}
	note, retry, err := s.dispatch(ctx, ch, msg)
	return msg.subject, note, retry, err
}

// compose monta a mensagem de uma notificação. channelID é o destinatário (o resumo de cada um só traz o que é dele).
func (s *Service) compose(ctx context.Context, kind, ref string, rule *store.Rule, channelID int64) (*message, error) {
	brand := LoadBrand(ctx, s.Store)
	switch kind {
	case "run":
		id, _ := strconv.ParseInt(ref, 10, 64)
		run, err := s.Store.GetRun(ctx, id)
		if err != nil {
			return nil, errors.New("execução não encontrada")
		}
		job, _ := s.Store.GetJob(ctx, run.JobID)
		jk := ""
		if job != nil {
			jk = job.Kind
		}
		loc := s.locOf(rule.Params.Timezone)
		row := s.runRow(ctx, *run, jk)
		logs := s.runLogLines(ctx, *run, loc)
		attachPDF, attachLogs := rule.Params.AttachPDF, rule.Params.AttachLogs
		if rule.Managed == "job" { // os anexos são escolhidos em cada job (0.0.85)
			if al, err := s.Store.GetJobAlerts(ctx, run.JobID); err == nil {
				attachPDF, attachLogs = al.AttachPDF, al.AttachLogs
			}
		}
		ev := report.RunEvent{Brand: brand, Loc: loc, Run: row, History: s.jobHistory(ctx, *run, jk), AttachPDF: attachPDF, AttachLog: attachLogs, Now: s.now()}
		ev.Next, ev.NextKind = s.nextRun(ctx, job)
		m := &message{subject: ev.Subject(), text: ev.Text(), html: ev.HTML(), telegram: ev.Telegram(), images: ev.Images()}
		stamp := fileStamp(run, loc)
		if attachPDF {
			pdf, err := ev.PDF()
			if err != nil {
				return nil, fmt.Errorf("não foi possível gerar o PDF: %w", err)
			}
			m.atts = append(m.atts, Attachment{Name: "Relatório - " + fileName(run.JobName) + " - " + stamp + ".pdf", MIME: "application/pdf", Data: pdf})
		}
		if attachLogs && len(logs) > 0 {
			m.atts = append(m.atts, Attachment{Name: "Log - " + fileName(run.JobName) + " - " + stamp + ".log", MIME: "text/plain; charset=utf-8", Data: []byte(logHeader(*run, loc) + strings.Join(capLines(logs, maxLogBytes), "\n") + "\n")})
		}
		return m, nil
	case "back":
		id, ts, _ := parseAgentRef(ref)
		a, err := s.Store.AgentByID(ctx, id)
		if err != nil {
			return nil, errors.New("agente não encontrado")
		}
		since := time.Unix(ts, 0)
		ev := report.AgentEvent{Brand: brand, Loc: s.locOf(rule.Params.Timezone), Agent: report.AgentRow{Name: a.Name, LastSeen: a.LastSeenAt, Version: a.AgentVersion}, Back: true, Since: &since}
		return &message{subject: ev.Subject(), text: ev.Text(), html: ev.HTML(), telegram: ev.Telegram()}, nil
	case "offline":
		idStr, _, _ := strings.Cut(ref, ":")
		id, _ := strconv.ParseInt(idStr, 10, 64)
		a, err := s.Store.AgentByID(ctx, id)
		if err != nil {
			return nil, errors.New("agente não encontrado")
		}
		if !a.AlertsOffline() { // marcado depois do aviso entrar na fila (0.0.70)
			return &message{skip: "agente sem aviso de offline (desligado de propósito ou pausado)"}, nil
		}
		min := rule.Params.OfflineMin
		if min <= 0 || rule.Managed == "offline" { // o dos responsáveis é fixo (0.0.85)
			min = defaultOfflineMin
		}
		ev := report.AgentEvent{Brand: brand, Loc: s.locOf(rule.Params.Timezone), Agent: report.AgentRow{Name: a.Name, LastSeen: a.LastSeenAt, Version: a.AgentVersion}, Minutes: min}
		return &message{subject: ev.Subject(), text: ev.Text(), html: ev.HTML(), telegram: ev.Telegram()}, nil
	case "daily", "test", "manual":
		loc := s.locOf(rule.Params.Timezone)
		now := s.now()
		p := rule.Params
		from, to := now.Add(-24*time.Hour), now
		if rule.Managed == "summary" {
			// o resumo de cada destinatário só traz os agentes e os roteadores de que ele é responsável (0.0.85)
			var err error
			if p, err = s.scopeOf(ctx, p, channelID); err != nil {
				return nil, err
			}
			if !p.Scoped() {
				return &message{skip: "o destinatário não é responsável por nenhum agente ou roteador"}, nil
			}
			if p.Freq == "weekly" || p.Freq == "monthly" { // enviar agora: o período inteiro até agora
				from = cycleStart(p, now, loc)
			}
		}
		// resumo da estratégia: o ciclo vai do horário de resumo anterior até o deste envio
		if at, err := time.ParseInLocation("2006-01-02 15:04", ref, loc); kind == "daily" && err == nil {
			from, to = cycleStart(p, at, loc), at
		}
		d, err := CollectScoped(ctx, s.Store, brand, now, from, to, loc, p)
		if err != nil {
			return nil, err
		}
		d.Cycle = rule.Managed == "summary"
		d.Freq = p.Freq
		if kind == "daily" && rule.Params.OnlyProblems && d.Overall == "ok" {
			return &message{skip: "tudo certo, relatório não enviado (só em caso de problemas)"}, nil
		}
		// as execuções do resumo, com as etapas e o detalhe de cada uma (bancos, pastas, roteador)
		runs := s.scopedRuns(ctx, from, to, p)
		s.fillDetails(ctx, d, runs)
		d.AttachPDF, d.AttachLogs = rule.Params.AttachPDF, rule.Params.AttachLogs && len(runs) > 0
		m := &message{subject: d.Subject(), text: d.Text(), html: d.HTML(), telegram: d.Telegram(), images: d.Images()}
		if kind == "test" {
			m.subject = "[TESTE] " + m.subject
			m.telegram = "<b>[TESTE]</b> " + m.telegram
		}
		stamp := d.To.In(loc).Format("2006-01-02 15h04")
		if d.AttachPDF {
			pdf, err := d.PDF()
			if err != nil {
				return nil, fmt.Errorf("não foi possível gerar o PDF: %w", err)
			}
			name := "Relatório de backup - " + stamp + ".pdf"
			m.atts = append(m.atts, Attachment{Name: name, MIME: "application/pdf", Data: pdf})
			if rule.Managed == "" { // regra antiga: o PDF também vai ao Telegram
				m.pdf, m.pdfName = pdf, "Relatorio-Backup-"+d.Generated.In(loc).Format("2006-01-02")+".pdf"
			}
		}
		if d.AttachLogs {
			z, err := s.logsZip(ctx, runs, loc)
			if err != nil {
				return nil, err
			}
			m.atts = append(m.atts, Attachment{Name: "Logs dos backups - " + stamp + ".zip", MIME: "application/zip", Data: z})
		}
		return m, nil
	}
	return nil, fmt.Errorf("tipo de notificação desconhecido: %s", kind)
}

func (s *Service) dispatch(ctx context.Context, ch *store.Channel, m *message) (note string, retry bool, err error) {
	plain, err := s.Box.Open(ch.Config)
	if err != nil {
		return "", false, fmt.Errorf("não foi possível ler a configuração do canal: %w", err)
	}
	switch ch.Type {
	case TypeContact:
		var c Contact
		if err := json.Unmarshal([]byte(plain), &c); err != nil {
			return "", false, err
		}
		return s.sendContact(ctx, ch.TeamID, c, m)
	case "email":
		cfg, to, err := s.mailFor(ctx, plain)
		if err != nil {
			return "", false, err
		}
		if err := s.sendEmail(ctx, cfg, to, m); err != nil {
			return "", true, err
		}
		return "", false, nil
	case "telegram":
		cfg, err := s.telegramFor(ctx, plain)
		if err != nil {
			return "", false, err
		}
		ok, failed, first := s.sendTelegram(ctx, cfg, cfg.ChatIDs, m)
		switch {
		case len(failed) == 0:
			return "", false, nil
		case ok == 0:
			return "", true, first // nenhuma entrega: pode repetir sem duplicar
		}
		// entrega parcial: não repete (duplicaria nos chats que já receberam); fica registrado no histórico
		return fmt.Sprintf("falhou em %d de %d chats: %s", len(failed), len(cfg.ChatIDs), first.Error()), false, nil
	}
	return "", false, fmt.Errorf("tipo de canal desconhecido: %s", ch.Type)
}

// sendContact manda pelo e-mail e pelo Telegram do destinatário. Repete só se nada chegou; entrega parcial fica anotada.
func (s *Service) sendContact(ctx context.Context, team int64, c Contact, m *message) (note string, retry bool, err error) {
	total, ok := 0, 0
	var problems []string
	var first error
	canRetry := false
	fail := func(what string, e error, again bool) {
		problems = append(problems, what+": "+e.Error())
		if first == nil {
			first = fmt.Errorf("%s: %w", what, e)
		}
		canRetry = canRetry || again
	}
	if len(c.Emails) > 0 {
		total++
		cfg, _, ready, e := LoadMailIn(ctx, s.Store, s.Box, team, c.MailSender) // o remetente do destinatário (0.0.83), na equipe dele (0.0.90)
		switch {
		case e != nil:
			fail("e-mail", e, false)
		case !ready:
			fail("e-mail", errors.New("o remetente de e-mail não está configurado (Notificações › Remetentes)"), false)
		default:
			if e := s.sendEmail(ctx, cfg, c.Emails, m); e != nil {
				fail("e-mail", e, true)
			} else {
				ok++
			}
		}
	}
	if len(c.Telegram) > 0 {
		total += len(c.Telegram)
		bot, _, ready, e := LoadBotIn(ctx, s.Store, s.Box, team, c.TgSender) // o bot do destinatário (0.0.83), na equipe dele (0.0.90)
		switch {
		case e != nil:
			fail("Telegram", e, false)
		case !ready:
			fail("Telegram", errors.New("o bot do Telegram não está configurado (Notificações › Remetentes)"), false)
		default:
			n, failed, e := s.sendTelegram(ctx, TelegramConfig{Token: bot.Token}, c.Telegram, m)
			ok += n
			if len(failed) > 0 {
				fail("Telegram "+strings.Join(failed, ", "), e, true)
			}
		}
	}
	switch {
	case first == nil:
		return "", false, nil
	case ok == 0:
		return "", canRetry, first
	}
	return fmt.Sprintf("falhou em %d de %d envios: %s", total-ok, total, strings.Join(problems, "; ")), false, nil
}

func (s *Service) sendEmail(ctx context.Context, cfg EmailConfig, to []string, m *message) error {
	brand := LoadBrand(ctx, s.Store)
	var inlines []Inline
	if len(brand.LogoPNG) > 0 {
		inlines = append(inlines, Inline{CID: "logo", MIME: brand.LogoMIME, Data: brand.LogoPNG})
	}
	for _, im := range m.images {
		inlines = append(inlines, Inline{CID: im.CID, MIME: im.MIME, Data: im.Data})
	}
	raw, err := BuildMessage(cfg, to, m.subject, m.text, m.html, inlines, m.atts, s.now())
	if err != nil {
		return err
	}
	return SendMail(ctx, cfg, to, raw)
}

// sendTelegram manda a mensagem (e o PDF, nas regras antigas) a cada chat; devolve quantos receberam e quais falharam.
func (s *Service) sendTelegram(ctx context.Context, cfg TelegramConfig, chats []string, m *message) (ok int, failed []string, first error) {
	for _, chat := range chats {
		e := s.Telegram.SendMessage(ctx, cfg, chat, m.telegram)
		if e == nil && m.pdf != nil {
			e = s.Telegram.SendDocument(ctx, cfg, chat, m.pdfName, "application/pdf", m.pdf, "")
		}
		if e != nil {
			failed = append(failed, chat)
			if first == nil {
				first = e
			}
			continue
		}
		ok++
	}
	return ok, failed, first
}

// ---------------------------------------------------------------- uso pela API

// SendTest envia agora, de forma síncrona, um relatório de exemplo (com PDF) para o canal — a "prova" de que está configurado.
func (s *Service) SendTest(ctx context.Context, channelID int64) error {
	ch, err := s.Store.GetChannel(ctx, channelID)
	if err != nil {
		return err
	}
	rule := &store.Rule{Event: "daily_report", Params: store.RuleParams{AttachPDF: true, Timezone: DefaultTZ}}
	msg, err := s.compose(ctx, "test", "", rule, 0)
	if err != nil {
		return err
	}
	note, _, err := s.dispatch(ctx, ch, msg)
	if err != nil {
		return err
	}
	if note != "" {
		return errors.New(note)
	}
	return nil
}

// Preview devolve o relatório diário (agora) e seu PDF.
func (s *Service) Preview(ctx context.Context) (*report.Daily, []byte, error) {
	return s.PreviewIn(ctx, store.ScopeAll)
}

// PreviewIn é o Preview só com as máquinas do escopo (equipes, 0.0.87): os agentes dele e os roteadores MikroTik
// com backup individual feitos por eles. Um escopo sem agente nenhum não monta relatório.
func (s *Service) PreviewIn(ctx context.Context, sc store.Scope) (*report.Daily, []byte, error) {
	now := s.now()
	var d *report.Daily
	var err error
	if sc.All {
		d, err = Collect(ctx, s.Store, LoadBrand(ctx, s.Store), now, s.locOf(DefaultTZ))
	} else {
		ids := sc.AgentIDs()
		if len(ids) == 0 {
			return nil, nil, ErrNothingInScope
		}
		p := store.RuleParams{AgentIDs: ids}
		if jobs, jerr := s.Store.ListJobs(ctx); jerr == nil {
			for _, j := range store.TopLevel(jobs) {
				if store.CoverKind(j) == "mikrotik" && sc.Agent(j.AgentID) {
					p.RouterJobIDs = append(p.RouterJobIDs, j.ID)
				}
			}
		}
		d, err = CollectScoped(ctx, s.Store, LoadBrand(ctx, s.Store), now, now.Add(-24*time.Hour), now, s.locOf(DefaultTZ), p)
	}
	if err != nil {
		return nil, nil, err
	}
	s.fillDetails(ctx, d, nil) // o detalhe de cada execução (integridade, bancos, pastas, roteador), como no resumo enviado
	pdf, err := d.PDF()
	return d, pdf, err
}

// fillDetails põe em cada execução do resumo o detalhe lido do log e as etapas; sem ele, as garantias que vêm do log
// (como "Integridade conferida") saem como não cumpridas. runs, se vier, evita reler do banco as execuções já lidas.
func (s *Service) fillDetails(ctx context.Context, d *report.Daily, runs []store.Run) {
	byID := map[int64]store.Run{}
	for _, r := range runs {
		byID[r.ID] = r
	}
	for i, r := range d.Runs {
		sr, ok := byID[r.ID]
		if !ok && runs == nil {
			if got, err := s.Store.GetRun(ctx, r.ID); err == nil && got != nil {
				sr, ok = *got, true
			}
		}
		if ok {
			full := s.runRow(ctx, sr, r.Kind)
			d.Runs[i].Detail, d.Runs[i].Steps = full.Detail, full.Steps
		}
	}
}

// ErrNothingInScope: o usuário não enxerga nenhum agente (equipes, 0.0.87).
var ErrNothingInScope = errors.New("nenhum servidor nas suas equipes")

// QueueRuleNow enfileira a regra agora (relatório diário "enviar agora").
func (s *Service) QueueRuleNow(ctx context.Context, ruleID int64) error {
	r, err := s.Store.GetRule(ctx, ruleID)
	if err != nil {
		return err
	}
	if r.Event != "daily_report" {
		return errors.New("só regras de relatório diário podem ser enviadas manualmente")
	}
	ref := "manual-" + strconv.FormatInt(s.now().UnixNano(), 36)
	for _, cid := range r.ChannelIDs {
		if _, err := s.Store.Enqueue(ctx, r.ID, cid, "manual", ref, s.now()); err != nil {
			return err
		}
	}
	return nil
}

// nextRun devolve a próxima execução agendada do job e o tipo previsto (0.0.78), para o aviso dizer o que esperar. Sem
// agenda, com o job desligado, numa etapa (roda com o principal) ou com o agente pausado, não há próxima.
func (s *Service) nextRun(ctx context.Context, j *store.Job) (*time.Time, string) {
	if j == nil || !j.Enabled || j.ParentID != nil || strings.TrimSpace(j.Cron) == "" {
		return nil, ""
	}
	if a, err := s.Store.AgentByID(ctx, j.AgentID); err == nil && a.Paused() {
		return nil, ""
	}
	sc, err := sched.Parse(j.Cron, j.Timezone)
	if err != nil {
		return nil, ""
	}
	n := sc.Next(s.now())
	if n.IsZero() {
		return nil, ""
	}
	kind := ""
	if j.Kind == "files" || j.Kind == "" {
		kind = "full"
		if j.BackupMode == "incremental" {
			tz, err := time.LoadLocation(j.Timezone)
			if err != nil {
				tz = time.UTC
			}
			if int(n.In(tz).Weekday()) != j.FullWeekday {
				kind = "incremental"
			}
		}
	}
	return &n, kind
}
