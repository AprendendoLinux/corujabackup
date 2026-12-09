package problems

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/testutil"
)

func TestProblemasAbremEResolvemSozinhos(t *testing.T) {
	d := testutil.DB(t)
	st := store.New(d)
	ctx := context.Background()
	h := auth.SHA256Hex("tok-problemas")
	st.CreateEnrollToken(ctx, h, "tokio", 0, time.Now().UTC().Add(time.Hour))
	a, err := st.Enroll(ctx, h, "tokio", "linux", "amd64", "0.0.59", "10.0.0.9", auth.SHA256Hex("c"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", now, a.ID)
	jid, err := st.CreateJob(ctx, &store.Job{Name: "tokio - bancos", AgentID: a.ID, Kind: "files", Enabled: true, Cron: "30 0 * * *", Timezone: "America/Sao_Paulo", Paths: []string{"/etc"}, DestSubdir: "b", Keep: 3})
	if err != nil {
		t.Fatal(err)
	}
	tr := &Tracker{Store: st, Now: func() time.Time { return now }}
	run := func(uid, status, errTxt string, at time.Time) {
		t.Helper()
		if _, err := st.DB.Exec("INSERT INTO runs (uid, job_id, agent_id, trigger_kind, status, started_at, finished_at, error) VALUES (?,?,?,'schedule',?,?,?,?)",
			uid, jid, a.ID, status, at.Add(-time.Hour), at, errTxt); err != nil {
			t.Fatal(err)
		}
	}
	list := func(status string) []store.Problem {
		t.Helper()
		ps, _, err := st.ListProblems(ctx, status, 50)
		if err != nil {
			t.Fatal(err)
		}
		return ps
	}

	// 1) duas falhas seguidas: um problema só, com 2 ocorrências; aviso depois de falha não rebaixa a gravidade
	run("p1", "failed", "banco x: Unknown database 'sisgau' (1049)", now.Add(-48*time.Hour))
	run("p2", "warning", "banco x: salvo SEM os objetos com erro", now.Add(-24*time.Hour))
	if err := tr.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	open := list("open")
	if len(open) != 1 || open[0].Count != 2 || open[0].Severity != "failed" || open[0].JobName != "tokio - bancos" || !strings.Contains(open[0].FirstErr, "sisgau") || open[0].AgentVersionOpen != "0.0.59" {
		t.Fatalf("aberto: %+v", open)
	}
	// 2) o agente é atualizado e o backup seguinte passa: resolvido, com a versão nova registrada
	st.DB.Exec("UPDATE agents SET agent_version='0.0.60' WHERE id=?", a.ID)
	run("p3", "ok", "", now.Add(-time.Hour))
	run("p4", "canceled", "cancelado", now.Add(-30*time.Minute)) // cancelado não abre problema
	if err := tr.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := list("open"); len(got) != 0 {
		t.Fatalf("deveria estar resolvido: %+v", got)
	}
	res := list("resolved")
	if len(res) != 1 || res[0].ResolvedHow != "run_ok" || res[0].ResolvedRun == 0 || res[0].AgentVersionResolved != "0.0.60" || res[0].ResolvedAt == nil {
		t.Fatalf("resolvido: %+v", res)
	}
	// 3) nova falha depois de resolvido: problema novo
	run("p5", "missed", "o agente estava desconectado no horário", now.Add(-10*time.Minute))
	if err := tr.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := list("open"); len(got) != 1 || got[0].Severity != "missed" || got[0].Count != 1 {
		t.Fatalf("problema novo: %+v", got)
	}
	// 4) nota manual e resolver à mão
	pid := list("open")[0].ID
	if err := st.SetProblemNote(ctx, pid, "Liguei o agente de novo.", "Henrique", true, "0.0.61"); err != nil {
		t.Fatal(err)
	}
	p, _ := st.GetProblem(ctx, pid)
	if p.Status != "resolved" || p.ResolvedHow != "manual" || p.Note != "Liguei o agente de novo." || p.NoteBy != "Henrique" || p.ServerVersionResolved != "0.0.61" {
		t.Fatalf("manual: %+v", p)
	}
	// 5) agente sem contato há mais de 15 min: problema do agente; contato de volta: resolvido
	st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", now.Add(-20*time.Minute), a.ID)
	if err := tr.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	ag := list("open")
	if len(ag) != 1 || ag[0].Kind != "agent" || ag[0].Severity != "offline" || ag[0].AgentName != "tokio" {
		t.Fatalf("agente offline: %+v", ag)
	}
	if err := tr.Tick(ctx); err != nil { // de novo: não duplica
		t.Fatal(err)
	}
	if n := len(list("open")); n != 1 {
		t.Fatalf("duplicou o problema do agente: %d", n)
	}
	st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", now, a.ID)
	if err := tr.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := list("open"); len(got) != 0 {
		t.Fatalf("o agente voltou: %+v", got)
	}
	// 6) job excluído com problema aberto: resolvido como excluído, com o nome preservado
	run("p6", "failed", "no space left on device", now)
	tr.Tick(ctx)
	if _, err := st.DB.Exec("DELETE FROM jobs WHERE id=?", jid); err != nil {
		t.Fatal(err)
	}
	if err := tr.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	all := list("")
	if all[0].ResolvedHow != "job_deleted" || all[0].JobName != "tokio - bancos" {
		t.Fatalf("job excluído: %+v", all[0])
	}
}
