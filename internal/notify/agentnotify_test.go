package notify

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// queued devolve, por tipo de aviso, as listas que receberam a notificação de ref (ordenadas).
func (r *rig) queued(kind, ref string) []int64 {
	r.t.Helper()
	rows, err := r.st.DB.Query("SELECT channel_id FROM notifications WHERE kind=? AND ref=? ORDER BY channel_id", kind, ref)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out = append(out, id)
	}
	return out
}

func ids(v ...int64) []int64 {
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return v
}

func same(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// O aviso de cada execução vai só para os destinatários do job, cada um com os próprios eventos; os responsáveis pelo
// agente não recebem as execuções (só o offline, o "voltou" e o resumo).
func TestAvisoDeCadaJobSoParaOsDestinatariosDoJob(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	ti, cliente, dono := r.emailChannel("ti", 1), r.tgChannel("cliente", "222"), r.emailChannel("dono", 1)
	if err := r.st.SetAgentNotify(ctx, r.agent.ID, []int64{dono}); err != nil {
		t.Fatal(err)
	}
	al := store.JobAlerts{AttachPDF: true, Recipients: []store.JobRecipient{{ChannelID: ti, Events: []string{"ok", "failed", "failed"}}, {ChannelID: cliente, Events: []string{"failed"}}, {ChannelID: ti, Events: []string{"warning"}}}}
	if err := r.st.SetJobAlerts(ctx, r.jobID, al); err != nil {
		t.Fatal(err)
	}
	got, _ := r.st.GetJobAlerts(ctx, r.jobID)
	if len(got.Recipients) != 2 || got.Recipients[0].ChannelID != ti || len(got.Recipients[0].Events) != 2 || got.Recipients[0].Events[0] != "failed" || !got.AttachPDF || got.AttachLogs {
		t.Fatalf("avisos do job gravados: %+v", got)
	}
	// o espelho do formato antigo (para uma volta de versão)
	if jn, _ := r.st.GetJobNotify(ctx, r.jobID); jn.Mode != "custom" || !same(jn.ChannelIDs, ids(ti, cliente)) {
		t.Fatalf("espelho em job_notify: %+v", jn)
	}
	n := 0
	runOf := func(status, group string) string {
		n++
		id := r.run("a"+strconv.Itoa(n), status, r.now.Add(-time.Duration(60-n)*time.Minute), true, group)
		r.svc.OnRunFinished(ctx, id)
		return strconv.FormatInt(id, 10)
	}
	check := func(what string, got, want []int64) {
		t.Helper()
		if !same(got, want) {
			t.Fatalf("%s: destinatários %v, esperado %v", what, got, want)
		}
	}
	check("falha: os dois do job (o responsável pelo agente não)", r.queued("run", runOf("failed", "")), ids(ti, cliente))
	check("perdido conta como falha", r.queued("run", runOf("missed", "")), ids(ti, cliente))
	check("sucesso: só quem marcou sucesso", r.queued("run", runOf("ok", "")), ids(ti))
	check("com avisos: ninguém marcou", r.queued("run", runOf("warning", "")), ids())
	check("etapa: quem avisa é o principal", r.queued("run", runOf("failed", "g1")), ids())
	// "não avisar": sem destinatários
	if err := r.st.SetJobAlerts(ctx, r.jobID, store.JobAlerts{}); err != nil {
		t.Fatal(err)
	}
	check("não avisar", r.queued("run", runOf("failed", "")), ids())
	if jn, _ := r.st.GetJobNotify(ctx, r.jobID); jn.Mode != "off" {
		t.Fatalf("sem destinatários o espelho fica em não avisar: %+v", jn)
	}
}

// Offline vai para os responsáveis pelo agente, no prazo fixo de 15 minutos; quando o agente volta, quem recebeu o
// offline recebe o "voltou", uma vez. Sem aviso de offline ligado ou pausado, nada.
func TestOfflineEVoltouParaOsResponsaveis(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	dono, outro, nada := r.tgChannel("dono", "1"), r.tgChannel("outro", "2"), r.tgChannel("nada", "3")
	_ = nada
	offID, err := EnsureCarrier(ctx, r.st, "offline")
	if err != nil {
		t.Fatal(err)
	}
	r.st.SetAgentNotify(ctx, r.agent.ID, []int64{dono, outro})
	seen := r.now.Add(-14 * time.Minute)
	r.st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", seen, r.agent.ID)
	tick := func() {
		r.svc.lastSched = time.Time{}
		r.svc.scheduleChecks(ctx, r.now)
	}
	tick()
	ref := strconv.FormatInt(r.agent.ID, 10) + ":" + strconv.FormatInt(seen.Unix(), 10)
	if got := r.queued("offline", ref); len(got) != 0 {
		t.Fatalf("antes dos 15 minutos: %v", got)
	}
	r.now = r.now.Add(2 * time.Minute)
	tick()
	if got := r.queued("offline", ref); !same(got, ids(dono, outro)) {
		t.Fatalf("offline para os responsáveis: %v", got)
	}
	// os avisos são enviados (o "voltou" só vale para quem recebeu de verdade)
	r.st.DB.Exec("UPDATE notifications SET status='sent', subject='Agente offline' WHERE kind='offline'")
	r.st.DB.Exec("UPDATE notifications SET created_at=? WHERE kind='offline'", r.now)
	// ainda fora: nada de voltou
	tick()
	if got := r.queued("back", ref); len(got) != 0 {
		t.Fatalf("voltou antes de voltar: %v", got)
	}
	// volta: o "voltou" vai para os dois, uma vez só
	r.now = r.now.Add(30 * time.Minute)
	r.st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", r.now, r.agent.ID)
	tick()
	tick()
	if got := r.queued("back", ref); !same(got, ids(dono, outro)) {
		t.Fatalf("voltou: %v", got)
	}
	var subj string
	m, err := r.svc.compose(ctx, "back", ref, &store.Rule{ID: offID.ID, Managed: "offline", Params: store.RuleParams{Timezone: DefaultTZ}}, dono)
	if err != nil || m.skip != "" {
		t.Fatalf("mensagem do voltou: %v %+v", err, m)
	}
	subj = m.subject
	if !strings.Contains(subj, "Agente voltou") || !strings.Contains(m.telegram, "Tempo fora: 46min") {
		t.Fatalf("voltou: %q %q", subj, m.telegram)
	}
	// desligado de propósito: sem offline
	r.now = r.now.Add(time.Hour)
	r.st.DB.Exec("UPDATE agents SET offline_alert=0 WHERE id=?", r.agent.ID)
	tick()
	if n := len(r.queued("offline", strconv.FormatInt(r.agent.ID, 10)+":"+strconv.FormatInt(r.now.Add(-time.Hour).Unix(), 10))); n != 0 {
		t.Fatal("agente sem aviso de offline")
	}
}
