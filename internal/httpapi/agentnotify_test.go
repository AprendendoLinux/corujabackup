package httpapi

import (
	"context"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Responsáveis por agente e por roteador: só o administrador grava e vê; destinatários inexistentes são recusados; o
// roteador de uma etapa segue o agente do job (sem sino próprio); o destinatário marca as máquinas dele.
func TestResponsaveisPorAgenteERoteador(t *testing.T) {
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
		t.Fatalf("destinatário inexistente: %d", code)
	}
	if code, _ := adm.do("PUT", "/api/agents/9999/notify", map[string]any{"channel_ids": []int{l1}}); code != 404 {
		t.Fatalf("agente inexistente: %d", code)
	}
	if code, _ := adm.do("PUT", path, map[string]any{"links": []any{}}); code != 400 {
		t.Fatalf("o formato da 0.0.84 (com eventos) não vale mais: %d", code)
	}
	got := adm.mustOK("PUT", path, map[string]any{"channel_ids": []int{l2, l1, l2}})
	if ch := got["channel_ids"].([]any); len(ch) != 2 {
		t.Fatalf("sem repetição: %v", ch)
	}
	all := adm.mustOK("GET", "/api/agents/notify", nil)["agents"].(map[string]any)
	if ch, _ := all[itoa(int(a.ID))].([]any); len(ch) != 2 {
		t.Fatalf("responsáveis na listagem: %v", all)
	}
	ctx := context.Background()
	if r, _ := e.api.Store.ManagedRule(ctx, "offline"); r == nil {
		t.Fatal("o suporte do aviso de offline deveria existir")
	}

	// roteador individual: sino próprio; job de arquivos não é roteador
	files := int(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "web", "agent_id": a.ID, "paths": []string{"/etc"}})["id"].(float64))
	if code, _ := adm.do("PUT", "/api/jobs/"+itoa(files)+"/owners", map[string]any{"channel_ids": []int{l1}}); code != 404 {
		t.Fatalf("job de arquivos não tem responsáveis de roteador: %d", code)
	}
	rj, err := e.api.Store.CreateJob(ctx, mikrotikJob(a.ID))
	if err != nil {
		t.Fatal(err)
	}
	adm.mustOK("PUT", "/api/jobs/"+itoa(int(rj))+"/owners", map[string]any{"channel_ids": []int{l1}})
	if rt := adm.mustOK("GET", "/api/agents/notify", nil)["routers"].(map[string]any); len(rt[itoa(int(rj))].([]any)) != 1 {
		t.Fatalf("responsáveis pelo roteador: %v", rt)
	}

	// pelo destinatário: os agentes e os roteadores dele
	adm.mustOK("PUT", "/api/notifications/channels/"+itoa(l2)+"/agents", map[string]any{"agent_ids": []int{}, "router_job_ids": []int{int(rj)}})
	if code, _ := adm.do("PUT", "/api/notifications/channels/"+itoa(l2)+"/agents", map[string]any{"agent_ids": []int{}, "router_job_ids": []int{files}}); code != 400 {
		t.Fatalf("job de arquivos como roteador: %d", code)
	}
	ag, rt, _ := e.api.Store.Responsibilities(ctx)
	if len(ag[int64(l2)]) != 0 || len(rt[int64(l2)]) != 1 || len(ag[int64(l1)]) != 1 {
		t.Fatalf("responsabilidades: %v %v", ag, rt)
	}
	adm.mustOK("PUT", path, map[string]any{"channel_ids": []int{}})
	if all := adm.mustOK("GET", "/api/agents/notify", nil)["agents"].(map[string]any); len(all) != 0 {
		t.Fatalf("sem responsáveis: %v", all)
	}

	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-dest", "password": pw, "role": "viewer"} /* 0.0.90: o operador cuida das notificações da equipe; o leitor, não */)
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-dest", "password": pw})
	if code, _ := op.do("GET", "/api/agents/notify", nil); code != 403 {
		t.Errorf("leitor vendo os responsáveis: %d", code)
	}
	if code, _ := op.do("PUT", path, map[string]any{"channel_ids": []int{l1}}); code != 403 {
		t.Errorf("leitor gravando os responsáveis: %d", code)
	}
	if code, _ := op.do("PUT", "/api/jobs/"+itoa(int(rj))+"/owners", map[string]any{"channel_ids": []int{l1}}); code != 403 {
		t.Errorf("leitor gravando os responsáveis pelo roteador: %d", code)
	}
}

// mikrotikJob é um job MikroTik individual mínimo (direto no banco: o teste não precisa da conexão com o roteador).
func mikrotikJob(agentID int64) *store.Job {
	return &store.Job{Name: "borda", AgentID: agentID, Kind: "mikrotik", Enabled: true, Cron: "0 1 * * *", Timezone: "America/Sao_Paulo", DestSubdir: "mk", Keep: 3}
}
