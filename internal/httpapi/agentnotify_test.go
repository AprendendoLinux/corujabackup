package httpapi

import (
	"context"
	"testing"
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
