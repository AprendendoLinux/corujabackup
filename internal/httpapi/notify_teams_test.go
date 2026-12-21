package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/notify"
)

// Notificações por equipe (0.0.90): cada equipe cadastra os próprios destinatários, remetentes e resumos; o
// administrador vê tudo. Um destinatário de equipe só é responsável por máquinas dela; os vínculos do administrador
// que o operador não vê continuam quando ele grava os dele; o agente que muda de equipe perde os da equipe antiga.
func TestNotificacoesPorEquipe(t *testing.T) {
	f := newTeamsFixture(t)
	e, ctx := f.e, context.Background()
	e.api.Msg = &fakeMsg{}

	// destinatários: o da Azul nasce na Azul; a Azul não vê o da Verde
	chAzul := int64(f.azul.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "TI da Azul", "emails": []string{"ti@azul.example"}})["id"].(float64))
	if c, _ := e.api.Store.GetChannel(ctx, chAzul); c.TeamID != f.azulTeam {
		t.Fatalf("o destinatário nasce na equipe de quem cadastrou: %+v", c)
	}
	if b := getRaw(t, f.azul, "/api/notifications/channels"); strings.Contains(b, "TI da Verde") || !strings.Contains(b, "TI da Azul") {
		t.Fatalf("a Azul vê só os destinatários dela: %s", b)
	}
	if code, _ := f.azul.do("POST", "/api/notifications/channels", map[string]any{"name": "Intruso", "emails": []string{"x@x.example"}, "team_id": f.verdeTeam}); code != 400 {
		t.Fatalf("destinatário na equipe dos outros: %d", code)
	}
	// o mesmo nome em equipes diferentes pode
	f.adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "TI da Azul", "emails": []string{"central@x.example"}})
	if code, _ := f.nada.do("GET", "/api/notifications/channels", nil); code != 403 {
		t.Fatalf("leitor não mexe em notificações: %d", code)
	}

	// responsáveis: o destinatário da Azul não pode ser de um agente da Verde
	if code, _ := f.azul.do("PUT", "/api/notifications/channels/"+itoa(int(chAzul))+"/agents", map[string]any{"agent_ids": []int64{f.agVerde.ID}}); code != 400 {
		t.Fatalf("responsável por agente da outra equipe: %d", code)
	}
	if code, _ := f.adm.do("PUT", "/api/agents/"+itoa(int(f.agVerde.ID))+"/notify", map[string]any{"channel_ids": []int64{chAzul}}); code != 400 {
		t.Fatalf("nem o administrador liga o destinatário da Azul a um agente da Verde: %d", code)
	}
	// o administrador tem um destinatário do sistema responsável pelo agente da Azul
	central := int64(f.adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "Central", "emails": []string{"noc@x.example"}})["id"].(float64))
	f.adm.mustOK("PUT", "/api/agents/"+itoa(int(f.agAzul.ID))+"/notify", map[string]any{"channel_ids": []int64{central}})
	// a Azul grava os responsáveis dela: o do administrador continua, sem ela ver
	r := f.azul.mustOK("PUT", "/api/agents/"+itoa(int(f.agAzul.ID))+"/notify", map[string]any{"channel_ids": []int64{chAzul}})
	if ids := r["channel_ids"].([]any); len(ids) != 1 {
		t.Fatalf("a resposta mostra só os que ela vê: %v", r)
	}
	all, _ := e.api.Store.AllAgentNotify(ctx)
	if got := all[f.agAzul.ID]; len(got) != 2 {
		t.Fatalf("o responsável do administrador continua: %v", got)
	}
	if b := getRaw(t, f.azul, "/api/agents/notify"); strings.Contains(b, itoa(int(central))+"]") || strings.Contains(b, `"`+itoa(int(f.agVerde.ID))+`"`) {
		t.Fatalf("a lista de responsáveis da Azul não mostra o do administrador nem os agentes da Verde: %s", b)
	}
	// aviso do job: o da Azul só com destinatários que cabem; o do administrador continua
	f.adm.mustOK("PUT", "/api/jobs/"+itoa(int(f.jobAzul))+"/notify", map[string]any{"recipients": []map[string]any{{"channel_id": central, "events": []string{"failed"}}}})
	f.azul.mustOK("PUT", "/api/jobs/"+itoa(int(f.jobAzul))+"/notify", map[string]any{"recipients": []map[string]any{{"channel_id": chAzul, "events": []string{"failed", "ok"}}}})
	if a, _ := e.api.Store.GetJobAlerts(ctx, f.jobAzul); len(a.Recipients) != 2 {
		t.Fatalf("o destinatário do administrador continua no job: %+v", a)
	}
	if got := f.azul.mustOK("GET", "/api/jobs/"+itoa(int(f.jobAzul))+"/notify", nil)["recipients"].([]any); len(got) != 1 {
		t.Fatalf("a Azul vê só o dela no job: %v", got)
	}

	// o agente muda de equipe: perde o responsável e o destinatário do job da Azul; o do sistema fica
	f.adm.mustOK("PUT", "/api/agents/"+itoa(int(f.agAzul.ID))+"/team", map[string]any{"team_id": f.verdeTeam})
	all, _ = e.api.Store.AllAgentNotify(ctx)
	if got := all[f.agAzul.ID]; len(got) != 1 || got[0] != central {
		t.Fatalf("mudou de equipe: só o do sistema fica: %v", got)
	}
	if a, _ := e.api.Store.GetJobAlerts(ctx, f.jobAzul); len(a.Recipients) != 1 || a.Recipients[0].ChannelID != central {
		t.Fatalf("mudou de equipe: o job perde o destinatário da Azul: %+v", a)
	}
	f.adm.mustOK("PUT", "/api/agents/"+itoa(int(f.agAzul.ID))+"/team", map[string]any{"team_id": f.azulTeam})

	// resumos: o da Azul nasce na Azul, só com destinatários dela; os do administrador ficam como estão
	sum := func(name string, ch int64) map[string]any {
		return map[string]any{"name": name, "enabled": true, "freq": "daily", "times": []string{"07:00"}, "timezone": "America/Sao_Paulo", "channel_ids": []int64{ch}}
	}
	f.adm.mustOK("PUT", "/api/notify/strategy", map[string]any{"summaries": []any{sum("Diário", central)}})
	if code, _ := f.azul.do("PUT", "/api/notify/strategy", map[string]any{"summaries": []any{sum("Diário", f.chVerde)}}); code != 400 {
		t.Fatalf("resumo com destinatário da outra equipe: %d", code)
	}
	if code, _ := f.azul.do("PUT", "/api/notify/strategy", map[string]any{"summaries": []any{sum("Diário", central)}}); code != 400 {
		t.Fatalf("resumo da Azul com destinatário do sistema: %d", code)
	}
	st := f.azul.mustOK("PUT", "/api/notify/strategy", map[string]any{"summaries": []any{sum("Diário", chAzul)}}) // mesmo nome, outra equipe
	if s := st["summaries"].([]any); len(s) != 1 || s[0].(map[string]any)["team_id"] != float64(f.azulTeam) {
		t.Fatalf("a Azul vê só o resumo dela: %v", st)
	}
	if s := f.adm.mustOK("GET", "/api/notify/strategy", nil)["summaries"].([]any); len(s) != 2 {
		t.Fatalf("o administrador vê os dois resumos: %v", s)
	}
	// a Azul apaga os resumos dela: o do administrador continua
	f.azul.mustOK("PUT", "/api/notify/strategy", map[string]any{"summaries": []any{}})
	if s := f.adm.mustOK("GET", "/api/notify/strategy", nil)["summaries"].([]any); len(s) != 1 {
		t.Fatalf("o resumo do administrador continua: %v", s)
	}

	// remetentes: o da Azul nasce na Azul; ela não vê a configuração do padrão do sistema
	f.adm.mustOK("POST", "/api/notify/senders/mail/new", map[string]any{"name": "SMTP central", "host": "smtp.central.example", "port": 587, "security": "starttls", "auth": "login",
		"user": "backup@central.example", "password": "senha-central-secreta", "from": "backup@central.example"})
	f.azul.mustOK("POST", "/api/notify/senders/telegram/new", map[string]any{"name": "Bot da Azul", "token": "123456:AZUL-TOKEN-XXXXXXXXXXXXXXXX"})
	sv := f.azul.mustOK("GET", "/api/notify/senders", nil)
	f.azul.mustOK("POST", "/api/notify/senders/mail/new", map[string]any{"name": "SMTP da Azul", "host": "smtp.azul.example", "port": 465, "security": "ssl", "auth": "login",
		"user": "avisos@azul.example", "password": "senha-azul", "from": "avisos@azul.example"})
	sv = f.azul.mustOK("GET", "/api/notify/senders", nil)
	if b := jsonString(sv); !strings.Contains(b, "smtp.azul.example") {
		t.Fatalf("o remetente da Azul mostra a configuração dele: %s", b)
	}
	if b := jsonString(sv); strings.Contains(b, "smtp.central.example") || strings.Contains(b, "Bot da Verde") || !strings.Contains(b, "Bot da Azul") {
		t.Fatalf("a Azul vê só os remetentes dela e não a configuração do sistema: %s", b)
	}
	// o teste do remetente não reaproveita a senha do SMTP do sistema para quem não o vê
	if code, _ := f.azul.do("POST", "/api/notify/senders/mail/test", map[string]any{"id": 0, "host": "smtp.atacante.example", "port": 587, "security": "starttls", "auth": "login",
		"user": "backup@central.example", "from": "backup@central.example", "test_to": "eu@atacante.example"}); code != 400 {
		t.Fatalf("o teste da Azul não pode usar a senha gravada do sistema: %d", code)
	}

	// o remetente de cada destinatário: o escolhido (da equipe), senão o padrão da equipe, senão o do sistema
	_, name, _, _ := notify.LoadBotIn(ctx, e.api.Store, e.api.Box, f.azulTeam, 0)
	if name != "Bot da Azul" {
		t.Fatalf("padrão da equipe: %q", name)
	}
	_, name, _, _ = notify.LoadBotIn(ctx, e.api.Store, e.api.Box, f.azulTeam, f.sndVerde)
	if name != "Bot da Azul" {
		t.Fatalf("o bot da Verde nunca manda pela Azul: %q", name)
	}
	if _, name, _, _ = notify.LoadMailIn(ctx, e.api.Store, e.api.Box, f.azulTeam, 0); name != "SMTP da Azul" {
		t.Fatalf("o SMTP da equipe é o padrão dela: %q", name)
	}
	_, name, ok, _ := notify.LoadMailIn(ctx, e.api.Store, e.api.Box, f.verdeTeam, 0)
	if name != "SMTP central" || !ok {
		t.Fatalf("sem SMTP próprio, a equipe usa o padrão do sistema: %q %v", name, ok)
	}
	if _, name, _, _ = notify.LoadBotID(ctx, e.api.Store, e.api.Box, 0); name == "Bot da Azul" || name == "Bot da Verde" {
		t.Fatalf("o padrão do sistema nunca é o de uma equipe: %q", name)
	}

	// histórico de envios: a Azul vê só os dos destinatários dela
	rule, _ := notify.EnsureCarrier(ctx, e.api.Store, "job")
	_, _ = e.api.Store.Enqueue(ctx, rule.ID, chAzul, "run", "1", time.Now())
	_, _ = e.api.Store.Enqueue(ctx, rule.ID, f.chVerde, "run", "2", time.Now())
	_, _ = e.api.Store.Enqueue(ctx, rule.ID, central, "run", "3", time.Now())
	if n := f.azul.mustOK("GET", "/api/notifications/log", nil)["notifications"].([]any); len(n) != 1 {
		t.Fatalf("histórico da Azul: %v", n)
	}
	if n := f.adm.mustOK("GET", "/api/notifications/log", nil)["notifications"].([]any); len(n) != 3 {
		t.Fatalf("histórico do administrador: %v", n)
	}

	// excluir a equipe leva os destinatários, os remetentes e os resumos dela
	f.adm.mustOK("DELETE", "/api/teams/"+itoa(int(f.verdeTeam)), nil)
	if _, err := e.api.Store.GetChannel(ctx, f.chVerde); err == nil {
		t.Fatal("o destinatário da Verde vai junto com ela")
	}
	if _, err := e.api.Store.GetSender(ctx, f.sndVerde); err == nil {
		t.Fatal("o remetente da Verde vai junto com ela")
	}
}
