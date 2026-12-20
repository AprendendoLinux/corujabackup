package notify

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// run cria uma execução do job do rig começando em "start" (finished=false deixa rodando).
func (r *rig) run(uid, status string, start time.Time, finished bool, group string) int64 {
	ctx := context.Background()
	rep := store.Report{UID: uid, JobID: r.jobID, AgentID: r.agent.ID, Trigger: "schedule", Started: true, StartedAt: start, GroupUID: group}
	if finished {
		rep.Final, rep.Status, rep.FinishedAt, rep.BytesOutput, rep.Files = true, status, start.Add(5*time.Minute), 3<<20, 7
		if status == "failed" {
			rep.Error = "o destino recusou a gravação: sem espaço"
		}
	}
	rep.Logs = []store.RunLog{{Seq: 1, At: start, Level: "info", Text: "iniciando " + uid}, {Seq: 2, At: start.Add(time.Minute), Level: "error", Text: "linha de erro " + uid}}
	_, id, err := r.st.ApplyReportX(ctx, rep)
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *rig) managed(kind, event string, chans []int64, p store.RuleParams) int64 {
	id, err := r.st.CreateRule(context.Background(), &store.Rule{Name: "estratégia " + kind, Event: event, Managed: kind, Enabled: true, ChannelIDs: chans, Params: p})
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

func TestAvisoDoJobComAnexosETelegram(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	srv := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-smtp")
	tg := newFakeTG(t, tgToken)
	r.svc.Telegram = Telegram{Base: tg.URL}
	mail := r.emailChannel("mail", srv.Port())
	tgc := r.tgChannel("telegram", "111")
	r.st.SetJobAlerts(ctx, r.jobID, store.JobAlerts{AttachPDF: true, AttachLogs: true, Recipients: []store.JobRecipient{{ChannelID: mail, Events: []string{"failed"}}, {ChannelID: tgc, Events: []string{"ok"}}}})

	// falha: e-mail com o PDF da execução e o log completo
	r.svc.OnRunFinished(ctx, r.run("f1", "failed", r.now.Add(-10*time.Minute), true, ""))
	r.svc.Tick(ctx)
	ms := srv.Messages()
	if len(ms) != 1 {
		t.Fatalf("e-mail da falha: %d", len(ms))
	}
	_, parts := parseMail(t, ms[0].Data)
	var pdf, log string
	for k, v := range parts {
		if strings.HasPrefix(k, "application/pdf:Relatório - Backup web") {
			pdf = v
		}
		if strings.HasPrefix(k, "text/plain:Log - Backup web") {
			log = v
		}
	}
	if !strings.HasPrefix(pdf, "%PDF") || !strings.Contains(log, "linha de erro f1") || !strings.Contains(log, "Erro: o destino recusou") {
		t.Fatalf("anexos do aviso: %v", keys(parts))
	}
	// para o cliente final: o que aconteceu e a nota dos anexos, sem linhas de log no corpo (o log vai anexo)
	if h := parts["text/html"]; strings.Contains(h, "linha de erro f1") || !strings.Contains(h, "O que aconteceu") || !strings.Contains(h, "o destino recusou") || !strings.Contains(h, "Anexos.") {
		t.Fatal("e-mail da falha: sem o que aconteceu, sem a nota dos anexos ou com log no corpo")
	}
	// sucesso: só o Telegram (mensagem curta, sem documento)
	r.svc.OnRunFinished(ctx, r.run("o2", "ok", r.now.Add(-5*time.Minute), true, ""))
	r.svc.Tick(ctx)
	if len(srv.Messages()) != 1 || len(tg.Messages) != 1 || !strings.Contains(tg.Messages[0]["text"], "terminou com sucesso") || len(tg.Docs) != 0 {
		t.Fatalf("sucesso: %d e-mails, telegram %v, docs %v", len(srv.Messages()), tg.Messages, tg.Docs)
	}
	// os anexos são do job: sem anexo, o e-mail vai sem eles
	r.st.SetJobAlerts(ctx, r.jobID, store.JobAlerts{Recipients: []store.JobRecipient{{ChannelID: mail, Events: []string{"failed"}}}})
	r.svc.OnRunFinished(ctx, r.run("f3", "failed", r.now.Add(-4*time.Minute), true, ""))
	r.svc.Tick(ctx)
	ms = srv.Messages()
	if len(ms) != 2 {
		t.Fatalf("segunda falha: %d", len(ms))
	}
	_, parts = parseMail(t, ms[1].Data)
	for k := range parts {
		if strings.HasPrefix(k, "application/pdf") || strings.HasPrefix(k, "text/plain:") {
			t.Fatalf("sem anexos: %v", keys(parts))
		}
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestResumoConsolidadoComVariosHorariosECiclo(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	srv := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-smtp")
	mail := r.emailChannel("mail", srv.Port())
	sp, _ := time.LoadLocation("America/Sao_Paulo")
	day := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, sp) }
	r.managed("summary", "daily_report", []int64{mail}, store.RuleParams{Times: []string{"07:00", "19:00"}, Timezone: "America/Sao_Paulo", AttachPDF: true, AttachLogs: true, WaitMin: 30})
	r.st.AddAgentOwner(ctx, r.agent.ID, mail) // o resumo de cada um só traz as máquinas dele

	r.run("antes", "ok", day(25, 18, 0), true, "")        // ciclo anterior (antes das 19:00 de ontem)
	r.run("noite", "ok", day(25, 23, 0), true, "")        // neste ciclo
	r.run("cedo", "failed", day(26, 6, 0), true, "")      // neste ciclo
	busy := r.run("lento", "", day(26, 6, 50), false, "") // ainda rodando às 07:00

	// 07:05: espera o job em andamento (até 30 min)
	r.now = day(26, 7, 5).UTC()
	r.svc.lastSched = time.Time{}
	r.svc.Tick(ctx)
	if len(r.log()) != 0 {
		t.Fatal("deveria esperar o job em andamento")
	}
	// o job termina: o resumo sai no próximo minuto, com o ciclo 19:00 de ontem → 07:00 de hoje
	r.st.ApplyReport(ctx, store.Report{UID: "lento", JobID: r.jobID, AgentID: r.agent.ID, Final: true, Status: "ok", StartedAt: day(26, 6, 50), FinishedAt: day(26, 7, 6)})
	_ = busy
	r.now = day(26, 7, 7).UTC()
	r.svc.lastSched = time.Time{}
	r.svc.Tick(ctx)
	ms := srv.Messages()
	if len(ms) != 1 {
		t.Fatalf("resumo das 07:00: %d", len(ms))
	}
	m, parts := parseMail(t, ms[0].Data)
	subj := m.Header.Get("Subject")
	if !strings.Contains(parts["text/html"], "Resumo dos backups") || !strings.Contains(parts["text/html"], "cid:grafico-historico") || !strings.HasPrefix(parts["image/png:grafico-historico"], "\x89PNG") || strings.Contains(parts["text/html"], "linha de erro") {
		t.Fatalf("e-mail do resumo: %s %v", subj, keys(parts))
	}
	var z []byte
	for k, v := range parts {
		if strings.HasPrefix(k, "application/zip:Logs dos backups") {
			z = []byte(v)
		}
	}
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatalf("zip dos logs: %v %v", err, keys(parts))
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		if strings.Contains(string(b), "iniciando antes") {
			t.Fatal("o log do ciclo anterior não entra")
		}
	}
	if len(names) != 3 {
		t.Fatalf("logs do ciclo (noite, cedo, lento): %v", names)
	}
	// não repete; o das 19:00 é outro ciclo
	r.svc.lastSched = time.Time{}
	r.svc.Tick(ctx)
	if len(srv.Messages()) != 1 {
		t.Fatal("o resumo das 07:00 não pode repetir")
	}
	r.now = day(26, 19, 2).UTC()
	r.svc.lastSched = time.Time{}
	r.svc.Tick(ctx)
	if len(srv.Messages()) != 2 {
		t.Fatalf("resumo das 19:00: %d", len(srv.Messages()))
	}
	refs := map[string]bool{}
	for _, n := range r.log() {
		refs[n.Ref] = true
	}
	if !refs["2026-11-26 07:00"] || !refs["2026-11-26 19:00"] {
		t.Fatalf("um envio por horário: %v", refs)
	}
}

// Um resumo, vários destinatários: cada um recebe o próprio, só com as máquinas de que é responsável; quem não é
// responsável por nada não recebe.
func TestResumoPersonalizadoPorResponsavel(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	srv := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-smtp")
	dono, roteador, nada := r.emailChannel("dono", srv.Port()), r.emailChannel("roteador", srv.Port()), r.emailChannel("nada", srv.Port())
	sp, _ := time.LoadLocation("America/Sao_Paulo")
	at := func(h, m int) time.Time { return time.Date(2026, 11, 26, h, m, 0, 0, sp) }
	// um roteador com backup individual, feito pelo mesmo agente
	rj, err := r.st.CreateJob(ctx, &store.Job{Name: "Borda", AgentID: r.agent.ID, Kind: "mikrotik", Enabled: true, Cron: "0 1 * * *", Timezone: "America/Sao_Paulo", DestSubdir: "mk", Keep: 3})
	if err != nil {
		t.Fatal(err)
	}
	r.st.AddAgentOwner(ctx, r.agent.ID, dono)
	r.st.AddRouterOwner(ctx, rj, roteador)
	p := store.RuleParams{Times: []string{"07:00"}, Timezone: "America/Sao_Paulo", Label: "Diário"}
	if _, err := r.st.CreateRule(ctx, &store.Rule{Name: "Resumo", Event: "daily_report", Managed: "summary", Enabled: true, ChannelIDs: []int64{dono, roteador, nada}, Params: p}); err != nil {
		t.Fatal(err)
	}
	r.run("noite", "ok", at(2, 0), true, "")
	rep := store.Report{UID: "mk1", JobID: rj, AgentID: r.agent.ID, Trigger: "schedule", Started: true, StartedAt: at(1, 0), Final: true, Status: "failed", FinishedAt: at(1, 2), Error: "sem rota"}
	if _, _, err := r.st.ApplyReportX(ctx, rep); err != nil {
		t.Fatal(err)
	}
	r.now = at(7, 1).UTC()
	r.svc.lastSched = time.Time{}
	r.svc.Tick(ctx)
	if got := r.queued("daily", "2026-11-26 07:00"); !same(got, ids(dono, roteador)) {
		t.Fatalf("quem não é responsável por nada não recebe: %v", got)
	}
	ms := srv.Messages()
	if len(ms) != 2 {
		t.Fatalf("um resumo por responsável: %d", len(ms))
	}
	var htmls []string
	for _, m := range ms {
		_, parts := parseMail(t, m.Data)
		htmls = append(htmls, parts["text/html"])
	}
	var hDono, hRot string
	for _, h := range htmls {
		if strings.Contains(h, "Borda") {
			hRot = h
		} else {
			hDono = h
		}
	}
	if !strings.Contains(hDono, "1 servidor") || !strings.Contains(hDono, "Todos os backups concluídos com sucesso") || strings.Contains(hDono, "Borda") {
		t.Fatal("o resumo do responsável pelo agente traz o backup dele, sem o roteador individual")
	}
	if !strings.Contains(hRot, "1 roteador MikroTik") || strings.Contains(hRot, "Backup web") {
		t.Fatal("o resumo do responsável pelo roteador traz só o roteador")
	}
}

// Semanal e mensal: os dias, o ciclo e o e-mail somado por job.
func TestResumoSemanalEMensal(t *testing.T) {
	sp, _ := time.LoadLocation("America/Sao_Paulo")
	d := func(y int, m time.Month, day, h int) time.Time { return time.Date(y, m, day, h, 0, 0, 0, sp) }
	week := store.RuleParams{Freq: "weekly", Weekday: 1, Times: []string{"08:00"}}
	// 30/11/2026 é segunda-feira
	if s := summarySlots(week, d(2026, 11, 30, 9), sp); len(s) != 1 || !s[0].Equal(d(2026, 11, 30, 8)) {
		t.Fatalf("semanal na segunda: %v", s)
	}
	if s := summarySlots(week, d(2026, 12, 2, 9), sp); len(s) != 0 {
		t.Fatalf("semanal fora do dia: %v", s)
	}
	if c := cycleStart(week, d(2026, 11, 30, 8), sp); !c.Equal(d(2026, 11, 23, 8)) {
		t.Fatalf("ciclo semanal: %v", c)
	}
	last := store.RuleParams{Freq: "monthly", MonthDay: 0, Times: []string{"18:00"}}
	if s := summarySlots(last, d(2026, 2, 28, 19), sp); len(s) != 1 || !s[0].Equal(d(2026, 2, 28, 18)) {
		t.Fatalf("último dia de fevereiro: %v", s)
	}
	if s := summarySlots(last, d(2026, 2, 27, 19), sp); len(s) != 0 {
		t.Fatalf("antes do último dia: %v", s)
	}
	if c := cycleStart(last, d(2026, 3, 31, 18), sp); !c.Equal(d(2026, 2, 28, 18)) {
		t.Fatalf("ciclo do último dia: %v", c)
	}
	dia5 := store.RuleParams{Freq: "monthly", MonthDay: 5, Times: []string{"07:00", "19:00"}}
	if s := summarySlots(dia5, d(2026, 1, 5, 20), sp); len(s) != 1 || !s[0].Equal(d(2026, 1, 5, 7)) {
		t.Fatalf("mensal: um horário só: %v", s)
	}
	if c := cycleStart(dia5, d(2026, 1, 5, 7), sp); !c.Equal(d(2025, 12, 5, 7)) {
		t.Fatalf("ciclo mensal na virada do ano: %v", c)
	}
}

// O e-mail do semanal soma as execuções por job e detalha só as que não deram certo.
func TestResumoSemanalSomadoPorJob(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	srv := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-smtp")
	mail := r.emailChannel("mail", srv.Port())
	r.st.AddAgentOwner(ctx, r.agent.ID, mail)
	sp, _ := time.LoadLocation("America/Sao_Paulo")
	at := func(day, h int) time.Time { return time.Date(2026, 11, day, h, 0, 0, 0, sp) }
	// 30/11/2026, segunda-feira, 08:00: a semana de 23/11 a 30/11
	r.managed("summary", "daily_report", []int64{mail}, store.RuleParams{Freq: "weekly", Weekday: 1, Times: []string{"08:00"}, Timezone: "America/Sao_Paulo", Label: "Semanal", AttachPDF: true})
	for i, day := range []int{24, 25, 26, 27, 28} {
		st := "ok"
		if i == 2 {
			st = "failed"
		}
		r.run("s"+strconv.Itoa(day), st, at(day, 1), true, "")
	}
	r.run("antiga", "failed", at(20, 1), true, "") // fora da semana
	r.now = at(30, 8).Add(3 * time.Minute).UTC()
	r.svc.lastSched = time.Time{}
	r.svc.Tick(ctx)
	ms := srv.Messages()
	if len(ms) != 1 {
		t.Fatalf("semanal: %d", len(ms))
	}
	m, parts := parseMail(t, ms[0].Data)
	subj, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	h := parts["text/html"]
	if !strings.Contains(subj, "Resumo semanal dos backups") || !strings.Contains(subj, "Semanal") || !strings.Contains(subj, "23/11 a 30/11/2026") {
		t.Fatalf("assunto do semanal: %q", subj)
	}
	if !strings.Contains(h, "Por backup") || !strings.Contains(h, "O que não deu certo") || strings.Contains(h, "Panorama") || !strings.Contains(h, "Semana de") {
		t.Fatal("o semanal traz uma linha por job e o detalhe só das falhas")
	}
	if !strings.Contains(h, "o destino recusou") || strings.Contains(h, "20/11") {
		t.Fatal("só a falha da semana (a antiga fica de fora)")
	}
	var pdf string
	for k, v := range parts {
		if strings.HasPrefix(k, "application/pdf:") {
			pdf = v
		}
	}
	if !strings.HasPrefix(pdf, "%PDF") {
		t.Fatal("o PDF do semanal")
	}
}

func TestConversaoDasRegrasAntigasParaAEstrategia(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	a := r.tgChannel("A", "1")
	b := r.tgChannel("B", "2")
	r.rule("falhas", "run_failed", []int64{a}, store.RuleParams{})
	r.rule("avisos", "run_warning", []int64{b}, store.RuleParams{})
	r.rule("sucesso do web", "run_ok", []int64{b}, store.RuleParams{}, r.jobID)
	r.rule("diário", "daily_report", []int64{a}, store.RuleParams{Time: "08:30", Timezone: "America/Sao_Paulo", AttachPDF: true})
	r.rule("offline", "agent_offline", []int64{b}, store.RuleParams{OfflineMin: 20})
	n, err := ConvertLegacyRules(ctx, r.st)
	if err != nil || n != 5 {
		t.Fatalf("convertidas: %d %v", n, err)
	}
	job, _ := r.st.ManagedRule(ctx, "job")
	sum, _ := r.st.ManagedRule(ctx, "summary")
	off, _ := r.st.ManagedRule(ctx, "offline")
	if !job.Enabled || len(job.Params.Events) != 2 || len(job.ChannelIDs) != 2 {
		t.Fatalf("a cada job: %+v", job)
	}
	if !sum.Enabled || len(sum.Params.Times) != 1 || sum.Params.Times[0] != "08:30" || !sum.Params.AttachPDF || sum.ChannelIDs[0] != a {
		t.Fatalf("resumo: %+v", sum)
	}
	if !off.Enabled || off.Params.OfflineMin != 20 {
		t.Fatalf("offline: %+v", off)
	}
	jn, _ := r.st.GetJobNotify(ctx, r.jobID)
	if jn.Mode != "custom" || jn.Events[0] != "ok" {
		t.Fatalf("regra com filtro de job vira o ajuste do job: %+v", jn)
	}
	rules, _ := r.st.ListRules(ctx)
	if len(rules) != 3 {
		t.Fatalf("só ficam as regras da estratégia: %d", len(rules))
	}
	if n, _ := ConvertLegacyRules(ctx, r.st); n != 0 {
		t.Fatal("rodar de novo não muda nada")
	}
}
