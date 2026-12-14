package notify

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime"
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

func TestEstrategiaACadaJob(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	srv := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-smtp")
	tg := newFakeTG(t, tgToken)
	r.svc.Telegram = Telegram{Base: tg.URL}
	mail := r.emailChannel("mail", srv.Port())
	tgc := r.tgChannel("telegram", "111")
	r.managed("job", "run_any", []int64{mail}, store.RuleParams{Events: []string{"failed"}, AttachPDF: true, AttachLogs: true, Timezone: "America/Sao_Paulo"})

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
	// sucesso não está nos eventos: nada
	r.svc.OnRunFinished(ctx, r.run("o1", "ok", r.now.Add(-9*time.Minute), true, ""))
	// etapa de um job com várias etapas: quem avisa é o principal
	r.svc.OnRunFinished(ctx, r.run("s1", "failed", r.now.Add(-8*time.Minute), true, "grupo-1"))
	r.svc.Tick(ctx)
	if len(srv.Messages()) != 1 {
		t.Fatalf("sucesso e etapa não avisam: %d", len(srv.Messages()))
	}
	// job desligado: não avisa nem a falha
	r.st.SetJobNotify(ctx, r.jobID, store.JobNotify{Mode: "off"})
	r.svc.OnRunFinished(ctx, r.run("f2", "failed", r.now.Add(-7*time.Minute), true, ""))
	r.svc.Tick(ctx)
	if len(srv.Messages()) != 1 {
		t.Fatal("job com aviso desligado")
	}
	// job personalizado: só sucesso, só Telegram (mensagem curta, sem documento)
	r.st.SetJobNotify(ctx, r.jobID, store.JobNotify{Mode: "custom", Events: []string{"ok"}, ChannelIDs: []int64{tgc}})
	r.svc.OnRunFinished(ctx, r.run("f3", "failed", r.now.Add(-6*time.Minute), true, ""))
	r.svc.OnRunFinished(ctx, r.run("o2", "ok", r.now.Add(-5*time.Minute), true, ""))
	r.svc.Tick(ctx)
	if len(srv.Messages()) != 1 || len(tg.Messages) != 1 || !strings.Contains(tg.Messages[0]["text"], "terminou com sucesso") || len(tg.Docs) != 0 {
		t.Fatalf("personalizado: %d e-mails, telegram %v, docs %v", len(srv.Messages()), tg.Messages, tg.Docs)
	}
	// o padrão desligado não cala o job personalizado
	r.st.DB.Exec("UPDATE notification_rules SET enabled=0 WHERE managed='job'")
	r.svc.OnRunFinished(ctx, r.run("o3", "ok", r.now.Add(-4*time.Minute), true, ""))
	r.svc.Tick(ctx)
	if len(tg.Messages) != 2 {
		t.Fatalf("personalizado com o padrão desligado: %v", tg.Messages)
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

func TestResumoPorClienteSoComOsServidoresDele(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	srv := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-smtp")
	mail := r.emailChannel("mail", srv.Port())
	sp, _ := time.LoadLocation("America/Sao_Paulo")
	at := func(h, m int) time.Time { return time.Date(2026, 11, 26, h, m, 0, 0, sp) }
	base := store.RuleParams{Times: []string{"07:00"}, Timezone: "America/Sao_Paulo", AttachPDF: true, AttachLogs: true}
	a, b := base, base
	a.AgentIDs, a.Label = []int64{r.agent.ID}, "Cliente A"
	b.AgentIDs, b.Label = []int64{r.agent.ID + 999}, "Cliente B"
	if _, err := r.st.CreateRule(ctx, &store.Rule{Name: "Resumo A", Event: "daily_report", Managed: "summary", Enabled: true, ChannelIDs: []int64{mail}, Params: a}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.CreateRule(ctx, &store.Rule{Name: "Resumo B", Event: "daily_report", Managed: "summary", Enabled: true, ChannelIDs: []int64{mail}, Params: b}); err != nil {
		t.Fatal(err)
	}
	r.run("noite", "ok", at(2, 0), true, "")
	r.now = at(7, 1).UTC()
	r.svc.lastSched = time.Time{}
	r.svc.Tick(ctx)
	ms := srv.Messages()
	if len(ms) != 2 {
		t.Fatalf("um resumo por cliente: %d", len(ms))
	}
	got := map[string]string{}
	zips := map[string]bool{}
	for _, m := range ms {
		h, parts := parseMail(t, m.Data)
		subj, _ := new(mime.WordDecoder).DecodeHeader(h.Header.Get("Subject"))
		for k := range parts {
			if strings.HasPrefix(k, "application/zip:") {
				zips[subj] = true
			}
		}
		got[subj] = parts["text/html"]
	}
	var htmlA, htmlB, subjA string
	for s, h := range got {
		if strings.Contains(s, "Cliente A") {
			htmlA, subjA = h, s
		} else if strings.Contains(s, "Cliente B") {
			htmlB = h
		}
	}
	if htmlA == "" || htmlB == "" {
		t.Fatalf("assuntos com o nome do resumo: %v", keys(got))
	}
	if !strings.Contains(htmlA, "1 servidor") || !strings.Contains(htmlA, "Todos os backups concluídos com sucesso") || !zips[subjA] {
		t.Fatal("o resumo do cliente A traz o backup do servidor dele, com os logs")
	}
	if !strings.Contains(htmlB, "Nenhum backup rodou neste período") {
		t.Fatal("o resumo do cliente B não traz os servidores dos outros")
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
