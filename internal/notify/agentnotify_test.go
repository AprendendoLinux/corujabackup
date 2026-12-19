package notify

import (
	"context"
	"sort"
	"strconv"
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

// Os destinatários de um agente somam-se aos da estratégia (ou do job) nos avisos a cada job dos jobs dele, com os mesmos
// eventos, e no aviso de agente offline dele; "não avisar" no job cala todos; a mesma lista recebe uma vez só.
func TestDestinatariosDoAgente(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	geral, cliente, ambos := r.emailChannel("geral", 1), r.tgChannel("cliente", "222"), r.emailChannel("ambos", 1)
	r.managed("job", "run_any", []int64{geral, ambos}, store.RuleParams{Events: []string{"failed"}})
	offID := r.managed("offline", "agent_offline", []int64{geral}, store.RuleParams{OfflineMin: 10})
	if err := r.st.SetAgentNotify(ctx, r.agent.ID, []int64{cliente, ambos, cliente}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.st.AgentNotify(ctx, r.agent.ID); !same(got, ids(cliente, ambos)) {
		t.Fatalf("listas do agente: %v", got)
	}
	n := 0
	runOf := func(status string) string {
		n++
		id := r.run("a"+strconv.Itoa(n), status, r.now.Add(-time.Duration(60-n)*time.Minute), true, "")
		r.svc.OnRunFinished(ctx, id)
		return strconv.FormatInt(id, 10)
	}
	check := func(what string, got, want []int64) {
		t.Helper()
		if !same(got, want) {
			t.Fatalf("%s: listas %v, esperado %v", what, got, want)
		}
	}

	check("falha: estratégia + agente (a lista nos dois recebe uma vez)", r.queued("run", runOf("failed")), ids(geral, cliente, ambos))
	check("sucesso fora dos eventos da estratégia", r.queued("run", runOf("ok")), ids())

	r.st.DB.Exec("UPDATE notification_rules SET enabled=0 WHERE managed='job'")
	check("estratégia desligada: só o agente, com os eventos dela", r.queued("run", runOf("failed")), ids(cliente, ambos))

	r.st.SetJobNotify(ctx, r.jobID, store.JobNotify{Mode: "custom", Events: []string{"ok"}, ChannelIDs: []int64{geral}})
	check("job personalizado: falha não está nos eventos dele", r.queued("run", runOf("failed")), ids())
	check("job personalizado: sucesso vai para as listas do job e do agente", r.queued("run", runOf("ok")), ids(geral, cliente, ambos))

	r.st.SetJobNotify(ctx, r.jobID, store.JobNotify{Mode: "off"})
	check("job em \"não avisar\"", r.queued("run", runOf("failed")), ids())

	// agente offline: estratégia desligada -> só as listas do agente; ligada -> as duas
	r.st.DB.Exec("UPDATE notification_rules SET enabled=0 WHERE id=?", offID)
	seen := r.now.Add(-30 * time.Minute)
	r.st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", seen, r.agent.ID)
	ref := strconv.FormatInt(r.agent.ID, 10) + ":" + strconv.FormatInt(seen.Unix(), 10)
	r.svc.scheduleChecks(ctx, r.now)
	check("offline com a estratégia desligada", r.queued("offline", ref), ids(cliente, ambos))
	r.st.DB.Exec("UPDATE notification_rules SET enabled=1 WHERE id=?", offID)
	r.svc.scheduleChecks(ctx, r.now)
	check("offline com a estratégia ligada", r.queued("offline", ref), ids(geral, cliente, ambos))
	// dentro do prazo da estratégia: nada
	seen2 := r.now.Add(-5 * time.Minute)
	r.st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", seen2, r.agent.ID)
	r.svc.scheduleChecks(ctx, r.now)
	check("offline há 5 minutos (prazo de 10)", r.queued("offline", strconv.FormatInt(r.agent.ID, 10)+":"+strconv.FormatInt(seen2.Unix(), 10)), ids())

	// excluir a lista tira a lista do agente
	if err := r.st.DeleteChannel(ctx, cliente); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.st.AgentNotify(ctx, r.agent.ID); !same(got, ids(ambos)) {
		t.Fatalf("lista excluída continua no agente: %v", got)
	}
	if m, _ := r.st.AllAgentNotify(ctx); !same(m[r.agent.ID], ids(ambos)) || len(m) != 1 {
		t.Fatalf("todas as listas dos agentes: %v", m)
	}
}

// 0.0.84: cada destinatário do agente escolhe o que recebe (offline, falhas, avisos, sucessos), independente dos eventos
// da estratégia; o vínculo nunca editado segue a estratégia; "não avisar" no job continua calando todos.
func TestEventosPorDestinatarioDoAgente(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	geral, soOff, tudo, antigo := r.emailChannel("geral", 1), r.tgChannel("só offline", "111"), r.tgChannel("tudo", "222"), r.emailChannel("antigo", 1)
	r.managed("job", "run_any", []int64{geral}, store.RuleParams{Events: []string{"failed"}})
	r.managed("offline", "agent_offline", []int64{}, store.RuleParams{OfflineMin: 10})
	if err := r.st.SetAgentLinks(ctx, r.agent.ID, []store.AgentLink{
		{ChannelID: soOff, Events: []string{"offline"}},
		{ChannelID: tudo, Events: []string{"offline", "failed", "warning", "ok"}},
		{ChannelID: antigo}, // nunca editado: segue a estratégia
	}); err != nil {
		t.Fatal(err)
	}
	n := 0
	runOf := func(status string) string {
		n++
		id := r.run("e"+strconv.Itoa(n), status, r.now.Add(-time.Duration(60-n)*time.Minute), true, "")
		r.svc.OnRunFinished(ctx, id)
		return strconv.FormatInt(id, 10)
	}
	check := func(what string, got, want []int64) {
		t.Helper()
		if !same(got, want) {
			t.Fatalf("%s: listas %v, esperado %v", what, got, want)
		}
	}
	check("falha", r.queued("run", runOf("failed")), ids(geral, tudo, antigo))
	check("sucesso: só quem pediu sucesso (fora da estratégia)", r.queued("run", runOf("ok")), ids(tudo))
	check("aviso", r.queued("run", runOf("warning")), ids(tudo))

	seen := r.now.Add(-30 * time.Minute)
	r.st.DB.Exec("UPDATE agents SET last_seen_at=? WHERE id=?", seen, r.agent.ID)
	r.svc.scheduleChecks(ctx, r.now)
	check("offline", r.queued("offline", strconv.FormatInt(r.agent.ID, 10)+":"+strconv.FormatInt(seen.Unix(), 10)), ids(soOff, tudo, antigo))

	r.st.SetJobNotify(ctx, r.jobID, store.JobNotify{Mode: "off"})
	check("job em \"não avisar\" cala também os do agente", r.queued("run", runOf("failed")), ids())

	// pelo lado do destinatário: troca os agentes dele sem mexer nos outros destinatários
	if err := r.st.SetChannelLinks(ctx, soOff, nil); err != nil {
		t.Fatal(err)
	}
	links, _ := r.st.AgentLinks(ctx, r.agent.ID)
	if len(links) != 2 || links[0].ChannelID != tudo || links[1].ChannelID != antigo || links[1].Events != nil {
		t.Fatalf("vínculos depois de tirar o agente do destinatário: %+v", links)
	}
	// o formato antigo (só ids) mantém o que cada um que continua recebe
	if err := r.st.SetAgentNotify(ctx, r.agent.ID, []int64{tudo, soOff}); err != nil {
		t.Fatal(err)
	}
	links, _ = r.st.AgentLinks(ctx, r.agent.ID)
	if len(links) != 2 || len(links[0].Events) != 0 || len(links[1].Events) != 4 {
		t.Fatalf("formato antigo: %+v", links)
	}
}
