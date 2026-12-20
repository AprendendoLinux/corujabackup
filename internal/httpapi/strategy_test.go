package httpapi

import (
	"context"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Notificações › Resumos (0.0.85): frequência, horários, destinatários; e, de cada destinatário, do que é responsável
// e em quais jobs dele recebe também o sucesso ("Deixar só falhas e avisos").
func TestResumosNaAPI(t *testing.T) {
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
	if len(st["summaries"].([]any)) != 0 {
		t.Fatalf("padrão: %v", st)
	}
	sum := func(name, freq string) map[string]any {
		return map[string]any{"name": name, "enabled": true, "freq": freq, "weekday": 1, "month_day": 0, "times": []string{"19:00", "07:00", "07:00"}, "timezone": "America/Sao_Paulo", "channel_ids": []int{list}, "attach_pdf": true, "attach_logs": true, "wait_minutes": 30}
	}
	valid := func() map[string]any {
		return map[string]any{"summaries": []any{sum("Diário", "daily"), sum("Semanal", "weekly")}}
	}
	first := func(m map[string]any) map[string]any { return m["summaries"].([]any)[0].(map[string]any) }
	for name, mut := range map[string]func(m map[string]any){
		"destinatário inexistente":   func(m map[string]any) { first(m)["channel_ids"] = []int{9999} },
		"ligado sem destinatário":    func(m map[string]any) { first(m)["channel_ids"] = []int{} },
		"horário inválido":           func(m map[string]any) { first(m)["times"] = []string{"25:00"} },
		"resumo sem horário":         func(m map[string]any) { first(m)["times"] = []string{} },
		"fuso inválido":              func(m map[string]any) { first(m)["timezone"] = "Marte/Olympus" },
		"espera demais":              func(m map[string]any) { first(m)["wait_minutes"] = 999 },
		"resumo sem nome":            func(m map[string]any) { first(m)["name"] = "  " },
		"nome repetido":              func(m map[string]any) { first(m)["name"] = "semanal" },
		"frequência inválida":        func(m map[string]any) { first(m)["freq"] = "anual" },
		"dia da semana inválido":     func(m map[string]any) { first(m)["freq"], first(m)["weekday"] = "weekly", 7 },
		"dia do mês inválido":        func(m map[string]any) { first(m)["freq"], first(m)["month_day"] = "monthly", 31 },
		"servidor (não existe mais)": func(m map[string]any) { first(m)["agent_ids"] = []int{int(a.ID)} },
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
	s0, s1 := sums[0].(map[string]any), sums[1].(map[string]any)
	if ts := s0["times"].([]any); len(ts) != 2 || ts[0] != "07:00" || ts[1] != "19:00" || s0["freq"] != "daily" {
		t.Fatalf("diário: horários sem repetição e em ordem: %v", s0)
	}
	if ts := s1["times"].([]any); len(ts) != 1 || ts[0] != "07:00" || s1["freq"] != "weekly" || s1["weekday"].(float64) != 1 {
		t.Fatalf("semanal: um horário só: %v", s1)
	}
	ctx := context.Background()
	rs, _ := e.api.Store.ManagedRules(ctx, "summary")
	if len(rs) != 2 || rs[1].Params.Freq != "weekly" || rs[1].Params.Weekday != 1 || rs[0].Params.Label != "Diário" || rs[0].Params.Scoped() {
		t.Fatalf("regras dos resumos: %+v", rs)
	}
	// salvar de novo (com os ids) atualiza, sem duplicar; trocar os nomes entre si não colide
	again := valid()
	ss := again["summaries"].([]any)
	ss[0].(map[string]any)["id"], ss[0].(map[string]any)["name"] = s0["id"], "Semanal"
	ss[1].(map[string]any)["id"], ss[1].(map[string]any)["name"] = s1["id"], "Diário"
	adm.mustOK("PUT", "/api/notify/strategy", again)
	if rs, _ := e.api.Store.ManagedRules(ctx, "summary"); len(rs) != 2 {
		t.Fatalf("dois resumos: %d", len(rs))
	}
	if code, _ := adm.do("POST", "/api/notify/strategy/send-now", map[string]any{"id": 99999}); code != 404 {
		t.Fatalf("enviar um resumo inexistente: %d", code)
	}
	adm.mustOK("POST", "/api/notify/strategy/send-now", map[string]any{"id": s0["id"]})
	if len(fn.queued) != 1 {
		t.Fatalf("enviar o resumo agora: %v", fn.queued)
	}

	// responsável + sucesso no job: aparece em ok_jobs; "Deixar só falhas e avisos" tira o sucesso
	adm.mustOK("PUT", "/api/agents/"+itoa(int(a.ID))+"/notify", map[string]any{"channel_ids": []int{list}})
	adm.mustOK("PUT", "/api/jobs/"+itoa(jid)+"/notify", map[string]any{"recipients": []any{map[string]any{"channel_id": list, "events": []string{"ok", "failed"}}}, "attach_pdf": true, "attach_logs": true})
	v := adm.mustOK("GET", "/api/notify/strategy", nil)
	if ok := v["ok_jobs"].(map[string]any)[itoa(list)].([]any); len(ok) != 1 || int(ok[0].(float64)) != jid {
		t.Fatalf("sucesso em dobro: %v", v["ok_jobs"])
	}
	if ag := v["agents"].(map[string]any)[itoa(list)].([]any); len(ag) != 1 {
		t.Fatalf("responsável pelo agente: %v", v["agents"])
	}
	if r := adm.mustOK("POST", "/api/notifications/channels/"+itoa(list)+"/only-problems", nil); r["jobs"].(float64) != 1 {
		t.Fatalf("só falhas e avisos: %v", r)
	}
	if al, _ := e.api.Store.GetJobAlerts(ctx, int64(jid)); len(al.Recipients) != 1 || len(al.Recipients[0].Events) != 1 || al.Recipients[0].Events[0] != "failed" {
		t.Fatalf("sem o sucesso, com a falha: %+v", al)
	}
	if v := adm.mustOK("GET", "/api/notify/strategy", nil); len(v["ok_jobs"].(map[string]any)) != 0 {
		t.Fatalf("sem sucesso em dobro: %v", v["ok_jobs"])
	}
	// tirar um resumo da lista apaga a regra dele
	one := valid()
	one["summaries"] = []any{ss[0]}
	adm.mustOK("PUT", "/api/notify/strategy", one)
	if rs, _ := e.api.Store.ManagedRules(ctx, "summary"); len(rs) != 1 || rs[0].Params.Label != "Semanal" {
		t.Fatalf("resumo removido: %+v", rs)
	}

	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-est", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-est", "password": pw})
	for _, p := range []string{"/api/notify/strategy", "/api/jobs/" + itoa(jid) + "/notify"} {
		if code, _ := op.do("GET", p, nil); code != 403 {
			t.Errorf("operador em %s: %d", p, code)
		}
	}
	if code, _ := op.do("POST", "/api/notifications/channels/"+itoa(list)+"/only-problems", nil); code != 403 {
		t.Errorf("operador tirando o sucesso: %d", code)
	}
}

// O aviso de cada execução no job: destinatários com os próprios eventos, etapas recusadas e "aplicar a todos os jobs
// deste agente".
func TestAvisosDoJobNaAPI(t *testing.T) {
	e := newEnv(t)
	e.api.Notifier = &fakeNotifier{}
	e.api.Msg = &fakeMsg{}
	adm := setupAdmin(e)
	a := newAgent(t, e, "srv-job")
	b := newAgent(t, e, "srv-outro")
	j1 := int(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "web", "agent_id": a.ID, "paths": []string{"/etc"}})["id"].(float64))
	j2 := int(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "fotos", "agent_id": a.ID, "paths": []string{"/srv"}})["id"].(float64))
	j3 := int(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "outro", "agent_id": b.ID, "paths": []string{"/srv"}})["id"].(float64))
	adm.mustOK("PUT", "/api/notify/senders/mail", smtpOK)
	list := int(adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "TI", "type": "email", "email": map[string]any{"to": []string{"ti@x.com"}}})["id"].(float64))
	path := "/api/jobs/" + itoa(j1) + "/notify"
	if n := adm.mustOK("GET", path, nil); len(n["recipients"].([]any)) != 0 || n["attach_pdf"] != true {
		t.Fatalf("job novo: ninguém, com os anexos ligados: %v", n)
	}
	rec := func(ev ...string) map[string]any {
		return map[string]any{"recipients": []any{map[string]any{"channel_id": list, "events": ev}}, "attach_pdf": false, "attach_logs": true}
	}
	if code, _ := adm.do("PUT", path, rec()); code != 400 {
		t.Fatalf("destinatário sem eventos: %d", code)
	}
	if code, _ := adm.do("PUT", path, rec("talvez")); code != 400 {
		t.Fatalf("evento inválido: %d", code)
	}
	if code, _ := adm.do("PUT", path, map[string]any{"recipients": []any{map[string]any{"channel_id": 9999, "events": []string{"failed"}}}}); code != 400 {
		t.Fatalf("destinatário inexistente: %d", code)
	}
	adm.mustOK("PUT", path, rec("warning", "failed"))
	n := adm.mustOK("GET", path, nil)
	r0 := n["recipients"].([]any)[0].(map[string]any)
	if ev := r0["events"].([]any); len(ev) != 2 || ev[0] != "failed" || n["attach_pdf"] != false {
		t.Fatalf("avisos do job: %v", n)
	}
	// aplicar a todos os jobs do agente: o outro job do mesmo agente, não o do outro agente
	body := rec("ok")
	body["apply_agent"] = true
	if r := adm.mustOK("PUT", path, body); r["jobs"].(float64) != 2 {
		t.Fatalf("aplicado a: %v", r)
	}
	ctx := context.Background()
	for jid, want := range map[int]int{j1: 1, j2: 1, j3: 0} {
		if al, _ := e.api.Store.GetJobAlerts(ctx, int64(jid)); len(al.Recipients) != want {
			t.Fatalf("job %d: %+v", jid, al)
		}
	}
	// não avisar: sem destinatários
	adm.mustOK("PUT", path, map[string]any{"recipients": []any{}, "attach_pdf": true, "attach_logs": true})
	if al, _ := e.api.Store.GetJobAlerts(ctx, int64(j1)); len(al.Recipients) != 0 {
		t.Fatalf("não avisar: %+v", al)
	}
	if jn, _ := e.api.Store.GetJobNotify(ctx, int64(j1)); jn.Mode != "off" {
		t.Fatalf("espelho: %+v", jn)
	}
	_ = store.JobEvents
}
