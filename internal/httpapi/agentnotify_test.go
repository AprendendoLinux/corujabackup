package httpapi

import (
	"context"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Destinatários por agente: só o administrador grava e vê; listas inexistentes são recusadas; gravar cria as regras da
// estratégia (desligadas) que dão os eventos e o prazo de offline.
func TestDestinatariosPorAgente(t *testing.T) {
	e := newEnv(t)
	e.api.Notifier = &fakeNotifier{}
	e.api.Msg = &fakeMsg{}
	adm := setupAdmin(e)
	a := newAgent(t, e, "srv-dest")
	adm.mustOK("PUT", "/api/notify/senders/mail", smtpOK)
	l1 := int(adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "Cliente A", "type": "email", "email": map[string]any{"to": []string{"ti@cliente-a.com"}}})["id"].(float64))
	l2 := int(adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "Cliente A 2", "type": "email", "email": map[string]any{"to": []string{"dono@cliente-a.com"}}})["id"].(float64))
	path := "/api/agents/" + itoa(int(a.ID)) + "/notify"

	if code, _ := adm.do("PUT", path, map[string]any{"channel_ids": []int{l1, 9999}}); code != 400 {
		t.Fatalf("lista inexistente: %d", code)
	}
	if code, _ := adm.do("PUT", "/api/agents/9999/notify", map[string]any{"channel_ids": []int{l1}}); code != 404 {
		t.Fatalf("agente inexistente: %d", code)
	}
	got := adm.mustOK("PUT", path, map[string]any{"channel_ids": []int{l2, l1, l2}})
	if ch := got["channel_ids"].([]any); len(ch) != 2 {
		t.Fatalf("sem repetição: %v", ch)
	}
	all := adm.mustOK("GET", "/api/agents/notify", nil)["agents"].(map[string]any)
	if ch, _ := all[itoa(int(a.ID))].([]any); len(ch) != 2 {
		t.Fatalf("listas do agente na listagem: %v", all)
	}
	ctx := context.Background()
	for _, k := range []string{"job", "offline"} {
		if r, _ := e.api.Store.ManagedRule(ctx, k); r == nil || r.Enabled {
			t.Fatalf("regra %q da estratégia deveria existir, desligada: %+v", k, r)
		}
	}
	if r, _ := e.api.Store.ManagedRule(ctx, "offline"); r.Params.OfflineMin != 15 {
		t.Fatalf("prazo padrão de offline: %d", r.Params.OfflineMin)
	}
	adm.mustOK("PUT", path, map[string]any{"channel_ids": []int{}})
	if all := adm.mustOK("GET", "/api/agents/notify", nil)["agents"].(map[string]any); len(all) != 0 {
		t.Fatalf("sem listas: %v", all)
	}

	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-dest", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-dest", "password": pw})
	if code, _ := op.do("GET", "/api/agents/notify", nil); code != 403 {
		t.Errorf("operador vendo os destinatários: %d", code)
	}
	if code, _ := op.do("PUT", path, map[string]any{"channel_ids": []int{l1}}); code != 403 {
		t.Errorf("operador gravando os destinatários: %d", code)
	}
}

// Aviso de offline e pausa pelo painel (0.0.70): só o administrador; a pausa aparece no agente e nos jobs (sem próximo
// horário), e retomar devolve a agenda.
func TestPausaEAvisoDeOfflineDoAgente(t *testing.T) {
	e := newEnv(t)
	adm := setupAdmin(e)
	a := newAgent(t, e, "srv-pausa")
	ctx := context.Background()
	jid, err := e.api.Store.CreateJob(ctx, &store.Job{Name: "j", AgentID: a.ID, Kind: "files", Enabled: true, Cron: "10 0 * * *", Timezone: "UTC", Paths: []string{"/etc"}, DestSubdir: "j", Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/agents/" + itoa(int(a.ID))
	agentOf := func() map[string]any {
		for _, x := range adm.mustOK("GET", "/api/agents", nil)["agents"].([]any) {
			if m := x.(map[string]any); int64(m["id"].(float64)) == a.ID {
				return m
			}
		}
		t.Fatal("agente sumiu")
		return nil
	}
	jobOf := func() map[string]any {
		for _, x := range adm.mustOK("GET", "/api/jobs", nil)["jobs"].([]any) {
			if m := x.(map[string]any); int64(m["id"].(float64)) == jid {
				return m
			}
		}
		t.Fatal("job sumiu")
		return nil
	}
	if ag := agentOf(); ag["offline_alert"] != true || ag["paused_at"] != nil {
		t.Fatalf("padrão: avisa e não está pausado: %v", ag)
	}

	if code, _ := adm.do("PUT", base+"/offline-alert", map[string]any{}); code != 400 {
		t.Fatalf("sem enabled: %d", code)
	}
	adm.mustOK("PUT", base+"/offline-alert", map[string]any{"enabled": false})
	if ag := agentOf(); ag["offline_alert"] != false {
		t.Fatalf("aviso desligado: %v", ag)
	}

	adm.mustOK("POST", base+"/pause", nil)
	if ag := agentOf(); ag["paused_at"] == nil || ag["paused_by"] != "admin" {
		t.Fatalf("pausado: %v", ag)
	}
	if j := jobOf(); j["agent_paused"] != true || j["next_run_at"] != nil {
		t.Fatalf("job de servidor pausado, sem próximo horário: %v", j)
	}
	adm.mustOK("POST", base+"/pause", nil) // de novo: sem efeito
	adm.mustOK("POST", base+"/resume", nil)
	if ag := agentOf(); ag["paused_at"] != nil || ag["resumed_at"] == nil || ag["offline_alert"] != false {
		t.Fatalf("retomado, mantendo a escolha do aviso: %v", ag)
	}
	if j := jobOf(); j["agent_paused"] == true || j["next_run_at"] == nil {
		t.Fatalf("job volta à agenda: %v", j)
	}
	if code, _ := adm.do("POST", "/api/agents/9999/pause", nil); code != 404 {
		t.Fatalf("agente inexistente: %d", code)
	}

	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-pausa", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-pausa", "password": pw})
	for _, c := range [][2]string{{"POST", base + "/pause"}, {"POST", base + "/resume"}, {"PUT", base + "/offline-alert"}} {
		if code, _ := op.do(c[0], c[1], map[string]any{"enabled": true}); code != 403 {
			t.Errorf("operador em %s: %d", c[1], code)
		}
	}
}

// 0.0.84: o que cada destinatário recebe do agente, gravado pelo sino do agente ou pelo destinatário.
func TestEventosDosDestinatariosDoAgente(t *testing.T) {
	e := newEnv(t)
	e.api.Notifier = &fakeNotifier{}
	e.api.Msg = &fakeMsg{}
	adm := setupAdmin(e)
	a := newAgent(t, e, "srv-ev")
	b := newAgent(t, e, "srv-ev2")
	adm.mustOK("PUT", "/api/notify/senders/mail", smtpOK)
	grupo := int(adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "Grupo Infra", "emails": []string{"infra@x.com"}})["id"].(float64))
	ti := int(adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "TI", "emails": []string{"ti@x.com"}})["id"].(float64))
	path := "/api/agents/" + itoa(int(a.ID)) + "/notify"

	for name, ev := range map[string]any{"vazio": []string{}, "inválido": []string{"offline", "tudo"}} {
		if code, _ := adm.do("PUT", path, map[string]any{"links": []any{map[string]any{"channel_id": grupo, "events": ev}}}); code != 400 {
			t.Errorf("eventos %s: %d", name, code)
		}
	}
	adm.mustOK("PUT", path, map[string]any{"links": []any{
		map[string]any{"channel_id": grupo, "events": []string{"ok", "offline", "ok"}},
		map[string]any{"channel_id": ti}, // sem eventos: segue a estratégia
	}})
	links, _ := e.api.Store.AgentLinks(context.Background(), a.ID)
	if len(links) != 2 || jsonString(links[0].Events) != `["offline","ok"]` || links[1].Events != nil {
		t.Fatalf("vínculos pelo agente: %+v", links)
	}

	// pelo destinatário: o grupo passa a cuidar dos dois agentes (o vínculo da TI com o agente a continua)
	cpath := "/api/notifications/channels/" + itoa(grupo) + "/agents"
	if code, _ := adm.do("PUT", cpath, map[string]any{"links": []any{map[string]any{"agent_id": 9999, "events": []string{"offline"}}}}); code != 400 {
		t.Fatalf("agente inexistente: %d", code)
	}
	if code, _ := adm.do("PUT", "/api/notifications/channels/9999/agents", map[string]any{"links": []any{}}); code != 404 {
		t.Fatalf("destinatário inexistente: %d", code)
	}
	adm.mustOK("PUT", cpath, map[string]any{"links": []any{
		map[string]any{"agent_id": a.ID, "events": []string{"offline", "failed"}},
		map[string]any{"agent_id": b.ID, "events": []string{"offline"}},
	}})
	got := adm.mustOK("GET", "/api/agents/notify", nil)
	if n := len(got["links"].([]any)); n != 3 {
		t.Fatalf("todos os vínculos: %v", got["links"])
	}
	if jsonString(got["strategy_events"]) == "" {
		t.Fatalf("eventos da estratégia: %v", got)
	}
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-ev", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-ev", "password": pw})
	if code, _ := op.do("PUT", cpath, map[string]any{"links": []any{}}); code != 403 {
		t.Errorf("operador: %d", code)
	}
}
