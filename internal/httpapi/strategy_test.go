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
	if st["per_job"].(map[string]any)["enabled"] != false || st["summary"].(map[string]any)["times"].([]any)[0] != "07:00" {
		t.Fatalf("padrão: %v", st)
	}
	valid := func() map[string]any {
		return map[string]any{
			"per_job": map[string]any{"enabled": true, "events": []string{"failed", "warning"}, "channel_ids": []int{list}, "attach_pdf": true, "attach_logs": true},
			"summary": map[string]any{"enabled": true, "times": []string{"19:00", "07:00", "07:00"}, "timezone": "America/Sao_Paulo", "channel_ids": []int{list}, "attach_pdf": true, "attach_logs": true, "wait_minutes": 30},
			"offline": map[string]any{"enabled": true, "minutes": 20, "channel_ids": []int{list}},
		}
	}
	for name, mut := range map[string]func(m map[string]any){
		"evento inválido":     func(m map[string]any) { m["per_job"].(map[string]any)["events"] = []string{"talvez"} },
		"ligado sem eventos":  func(m map[string]any) { m["per_job"].(map[string]any)["events"] = []string{} },
		"ligado sem listas":   func(m map[string]any) { m["per_job"].(map[string]any)["channel_ids"] = []int{} },
		"lista inexistente":   func(m map[string]any) { m["summary"].(map[string]any)["channel_ids"] = []int{9999} },
		"horário inválido":    func(m map[string]any) { m["summary"].(map[string]any)["times"] = []string{"25:00"} },
		"resumo sem horário":  func(m map[string]any) { m["summary"].(map[string]any)["times"] = []string{} },
		"fuso inválido":       func(m map[string]any) { m["summary"].(map[string]any)["timezone"] = "Marte/Olympus" },
		"espera demais":       func(m map[string]any) { m["summary"].(map[string]any)["wait_minutes"] = 999 },
		"offline cedo demais": func(m map[string]any) { m["offline"].(map[string]any)["minutes"] = 1 },
	} {
		b := valid()
		mut(b)
		if code, _ := adm.do("PUT", "/api/notify/strategy", b); code != 400 {
			t.Errorf("%s: esperava 400, veio %d", name, code)
		}
	}
	got := adm.mustOK("PUT", "/api/notify/strategy", valid())
	if ts := got["summary"].(map[string]any)["times"].([]any); len(ts) != 2 || ts[0] != "07:00" || ts[1] != "19:00" {
		t.Fatalf("horários sem repetição e em ordem: %v", ts)
	}
	ctx := context.Background()
	if r, _ := e.api.Store.ManagedRule(ctx, "summary"); r == nil || r.Event != "daily_report" || r.Params.WaitMin != 30 || !r.Enabled {
		t.Fatalf("regra gerenciada do resumo: %+v", r)
	}
	// salvar de novo atualiza (não duplica)
	adm.mustOK("PUT", "/api/notify/strategy", valid())
	if rules, _ := e.api.Store.ListRules(ctx); len(rules) != 3 {
		t.Fatalf("três regras gerenciadas: %d", len(rules))
	}
	adm.mustOK("POST", "/api/notify/strategy/send-now", nil)
	if len(fn.queued) != 1 {
		t.Fatalf("enviar o resumo agora: %v", fn.queued)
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
