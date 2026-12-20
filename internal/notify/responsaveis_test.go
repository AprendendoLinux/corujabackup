package notify

import (
	"context"
	"slices"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// A conversão da 0.0.85: ninguém perde aviso, nada fica em dobro e roda uma vez só.
func TestConversaoParaResponsaveis(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	ch := map[string]int64{}
	for _, n := range []string{"geral", "custom", "offline", "todos", "cliente", "sino", "legado", "desligado"} {
		ch[n] = r.tgChannel(n, "1")
	}
	r.managed("job", "run_any", []int64{ch["geral"]}, store.RuleParams{Events: []string{"failed", "warning"}, AttachPDF: true})
	r.managed("offline", "agent_offline", []int64{ch["offline"]}, store.RuleParams{OfflineMin: 30})
	r.managed("summary", "daily_report", []int64{ch["todos"]}, store.RuleParams{Times: []string{"07:00"}, Label: "Todos"})
	sc := store.RuleParams{Times: []string{"07:00"}, Label: "Cliente", AgentIDs: []int64{r.agent.ID}}
	r.st.CreateRule(ctx, &store.Rule{Name: "Resumo cliente", Event: "daily_report", Managed: "summary", Enabled: true, ChannelIDs: []int64{ch["cliente"]}, Params: sc})
	r.st.CreateRule(ctx, &store.Rule{Name: "Resumo desligado", Event: "daily_report", Managed: "summary", Enabled: false, ChannelIDs: []int64{ch["desligado"]}, Params: store.RuleParams{Times: []string{"07:00"}, Label: "Desligado"}})
	mk := func(name, kind string) int64 {
		id, err := r.st.CreateJob(ctx, &store.Job{Name: name, AgentID: r.agent.ID, Kind: kind, Enabled: true, Cron: "0 1 * * *", Timezone: "America/Sao_Paulo", Paths: []string{"/x"}, DestSubdir: name, Keep: 3})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	custom, off, router := mk("custom", "files"), mk("calado", "files"), mk("borda", "mikrotik")
	r.st.SetJobNotify(ctx, custom, store.JobNotify{Mode: "custom", Events: []string{"ok"}, ChannelIDs: []int64{ch["custom"]}})
	r.st.SetJobNotify(ctx, off, store.JobNotify{Mode: "off"})
	r.st.SetAgentLinks(ctx, r.agent.ID, []store.AgentLink{{ChannelID: ch["sino"], Events: []string{"failed", "ok"}}, {ChannelID: ch["legado"]}})

	jobs, owners, err := ConvertResponsaveis(ctx, r.st, r.now)
	if err != nil || jobs != 3 || owners == 0 {
		t.Fatalf("convertidos: %d jobs, %d responsáveis, %v", jobs, owners, err)
	}
	recv := func(job int64) map[string][]string {
		al, _ := r.st.GetJobAlerts(ctx, job)
		out := map[string][]string{}
		for _, rc := range al.Recipients {
			for n, id := range ch {
				if id == rc.ChannelID {
					out[n] = rc.Events
				}
			}
		}
		return out
	}
	eq := func(a, b []string) bool { return slices.Equal(a, b) }
	// o job que seguia a estratégia: a cópia dela + os do sino (cada um com o que recebia)
	j := recv(r.jobID)
	if len(j) != 3 || !eq(j["geral"], []string{"failed", "warning"}) || !eq(j["sino"], []string{"failed", "ok"}) || !eq(j["legado"], []string{"failed", "warning"}) {
		t.Fatalf("job que seguia a estratégia: %v", j)
	}
	if al, _ := r.st.GetJobAlerts(ctx, r.jobID); !al.AttachPDF || al.AttachLogs {
		t.Fatalf("anexos da estratégia: %+v", al)
	}
	if j := recv(custom); len(j) != 3 || !eq(j["custom"], []string{"ok"}) || !eq(j["sino"], []string{"failed", "ok"}) || !eq(j["legado"], []string{"ok"}) {
		t.Fatalf("job personalizado: %v", j)
	}
	if j := recv(off); len(j) != 0 {
		t.Fatalf("não avisar continua sem ninguém: %v", j)
	}
	if j := recv(router); len(j) != 3 {
		t.Fatalf("roteador do agente, que seguia a estratégia: %v", j)
	}
	agentsOf, routersOf, _ := r.st.Responsibilities(ctx)
	for _, n := range []string{"offline", "todos", "cliente", "sino", "legado"} {
		if !slices.Contains(agentsOf[ch[n]], r.agent.ID) {
			t.Fatalf("%s vira responsável pelo agente: %v", n, agentsOf)
		}
	}
	for _, n := range []string{"geral", "custom", "desligado"} {
		if len(agentsOf[ch[n]]) > 0 {
			t.Fatalf("%s não é responsável por nada: %v", n, agentsOf)
		}
	}
	if !slices.Equal(routersOf[ch["todos"]], []int64{router}) || !slices.Equal(routersOf[ch["offline"]], []int64{router}) || len(routersOf[ch["cliente"]]) != 0 {
		t.Fatalf("o resumo de todos e o offline de todos incluem os roteadores; o do cliente, não: %v", routersOf)
	}
	// uma vez só
	if j, o, err := ConvertResponsaveis(ctx, r.st, r.now); j+o != 0 || err != nil {
		t.Fatalf("de novo: %d %d %v", j, o, err)
	}
}
