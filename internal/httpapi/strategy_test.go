package httpapi

import (
	"context"
	"testing"
)

func TestEstrategiaDeNotificacaoEAjustePorJob(t *testing.T) {
	e := newEnv(t)
	fn := &fakeNotifier{}
	e.api.Notifier = fn
	e.api.Msg = &fakeMsg{}
	adm := setupAdmin(e)
	a := newAgent(t, e, "srv-est")
	jid := int(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "web", "agent_id": a.ID, "paths": []string{"/etc"}})["id"].(float64))
	adm.mustOK("PUT", "/api/notify/senders/mail", smtpOK)
	list := int(adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "TI", "type": "email", "email": map[string]any{"to": []string{"ti@x.com"}}})["id"].(float64))

	st := adm.mustOK("GET", "/api/notify/strategy", nil)
	if st["per_job"].(map[string]any)["enabled"] != false || len(st["summaries"].([]any)) != 0 {
		t.Fatalf("padrão: %v", st)
	}
	sum := func(name string, agents []int64) map[string]any {
		return map[string]any{"name": name, "agent_ids": agents, "router_job_ids": []int{}, "enabled": true, "times": []string{"19:00", "07:00", "07:00"}, "timezone": "America/Sao_Paulo", "channel_ids": []int{list}, "attach_pdf": true, "attach_logs": true, "wait_minutes": 30}
	}
	valid := func() map[string]any {
		return map[string]any{
			"per_job":   map[string]any{"enabled": true, "events": []string{"failed", "warning"}, "channel_ids": []int{list}, "attach_pdf": true, "attach_logs": true},
			"summaries": []any{sum("Cliente A", []int64{a.ID}), sum("Todos os servidores", nil)},
			"offline":   map[string]any{"enabled": true, "minutes": 20, "channel_ids": []int{list}},
		}
	}
	first := func(m map[string]any) map[string]any { return m["summaries"].([]any)[0].(map[string]any) }
	for name, mut := range map[string]func(m map[string]any){
		"evento inválido":      func(m map[string]any) { m["per_job"].(map[string]any)["events"] = []string{"talvez"} },
		"ligado sem eventos":   func(m map[string]any) { m["per_job"].(map[string]any)["events"] = []string{} },
		"ligado sem listas":    func(m map[string]any) { m["per_job"].(map[string]any)["channel_ids"] = []int{} },
		"lista inexistente":    func(m map[string]any) { first(m)["channel_ids"] = []int{9999} },
		"horário inválido":     func(m map[string]any) { first(m)["times"] = []string{"25:00"} },
		"resumo sem horário":   func(m map[string]any) { first(m)["times"] = []string{} },
		"fuso inválido":        func(m map[string]any) { first(m)["timezone"] = "Marte/Olympus" },
		"espera demais":        func(m map[string]any) { first(m)["wait_minutes"] = 999 },
		"resumo sem nome":      func(m map[string]any) { first(m)["name"] = "  " },
		"nome repetido":        func(m map[string]any) { first(m)["name"] = "todos os servidores" },
		"servidor inexistente": func(m map[string]any) { first(m)["agent_ids"] = []int{99999} },
		"roteador inexistente": func(m map[string]any) { first(m)["router_job_ids"] = []int{jid} },
		"offline cedo demais":  func(m map[string]any) { m["offline"].(map[string]any)["minutes"] = 1 },
	} {
		b := valid()
		mut(b)
		if code, _ := adm.do("PUT", "/api/notify/strategy", b); code != 400 {
			t.Errorf("%s: esperava 400, veio %d", name, code)
		}
	}
	got := adm.mustOK("PUT", "/api/notify/strategy", valid())
	sums := got["summaries"].([]any)
	if len(sums) != 2 {
		t.Fatalf("dois resumos: %v", sums)
	}
	s0 := sums[0].(map[string]any)
	if ts := s0["times"].([]any); len(ts) != 2 || ts[0] != "07:00" || ts[1] != "19:00" {
		t.Fatalf("horários sem repetição e em ordem: %v", ts)
	}
	if s0["name"] != "Cliente A" || len(s0["agent_ids"].([]any)) != 1 || s0["id"].(float64) == 0 {
		t.Fatalf("resumo do cliente: %v", s0)
	}
	ctx := context.Background()
	rs, _ := e.api.Store.ManagedRules(ctx, "summary")
	if len(rs) != 2 || rs[0].Event != "daily_report" || rs[0].Params.WaitMin != 30 || !rs[0].Enabled || rs[0].Params.Label != "Cliente A" || !rs[0].Params.Covers(a.ID, 1, "files") || rs[0].Params.Covers(a.ID+1, 1, "files") || rs[1].Params.Scoped() {
		t.Fatalf("regras dos resumos: %+v", rs)
	}
	// salvar de novo (com os ids) atualiza, sem duplicar; trocar os nomes entre si não colide
	again := valid()
	ss := again["summaries"].([]any)
	ss[0].(map[string]any)["id"], ss[0].(map[string]any)["name"] = s0["id"], "Todos os servidores"
	ss[1].(map[string]any)["id"], ss[1].(map[string]any)["name"] = sums[1].(map[string]any)["id"], "Cliente A"
	adm.mustOK("PUT", "/api/notify/strategy", again)
	if rules, _ := e.api.Store.ListRules(ctx); len(rules) != 4 {
		t.Fatalf("quatro regras gerenciadas: %d", len(rules))
	}
	if code, _ := adm.do("POST", "/api/notify/strategy/send-now", map[string]any{"id": 99999}); code != 404 {
		t.Fatalf("enviar um resumo inexistente: %d", code)
	}
	adm.mustOK("POST", "/api/notify/strategy/send-now", map[string]any{"id": s0["id"]})
	if len(fn.queued) != 1 {
		t.Fatalf("enviar o resumo agora: %v", fn.queued)
	}
	// tirar um resumo da lista apaga a regra dele
	one := valid()
	one["summaries"] = []any{ss[0]}
	adm.mustOK("PUT", "/api/notify/strategy", one)
	if rs, _ := e.api.Store.ManagedRules(ctx, "summary"); len(rs) != 1 || rs[0].Params.Label != "Todos os servidores" {
		t.Fatalf("resumo removido: %+v", rs)
	}

	// ajuste por job
	if n := adm.mustOK("GET", "/api/jobs/"+itoa(jid)+"/notify", nil); n["mode"] != "default" {
		t.Fatalf("padrão do job: %v", n)
	}
	if code, _ := adm.do("PUT", "/api/jobs/"+itoa(jid)+"/notify", map[string]any{"mode": "custom", "events": []string{}, "channel_ids": []int{list}}); code != 400 {
		t.Fatalf("personalizado sem eventos: %d", code)
	}
	if code, _ := adm.do("PUT", "/api/jobs/"+itoa(jid)+"/notify", map[string]any{"mode": "talvez"}); code != 400 {
		t.Fatalf("modo inválido: %d", code)
	}
	adm.mustOK("PUT", "/api/jobs/"+itoa(jid)+"/notify", map[string]any{"mode": "custom", "events": []string{"ok"}, "channel_ids": []int{list}})
	if n := adm.mustOK("GET", "/api/jobs/"+itoa(jid)+"/notify", nil); n["mode"] != "custom" || n["events"].([]any)[0] != "ok" {
		t.Fatalf("personalizado: %v", n)
	}
	adm.mustOK("PUT", "/api/jobs/"+itoa(jid)+"/notify", map[string]any{"mode": "off"})
	adm.mustOK("PUT", "/api/jobs/"+itoa(jid)+"/notify", map[string]any{"mode": "default"})
	if n := adm.mustOK("GET", "/api/jobs/"+itoa(jid)+"/notify", nil); n["mode"] != "default" {
		t.Fatalf("de volta ao padrão: %v", n)
	}

	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-est", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-est", "password": pw})
	for _, p := range []string{"/api/notify/strategy", "/api/jobs/" + itoa(jid) + "/notify"} {
		if code, _ := op.do("GET", p, nil); code != 403 {
			t.Errorf("operador em %s: %d", p, code)
		}
	}
}
