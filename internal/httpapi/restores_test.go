package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Restaurações com registro próprio (0.0.65): cada pedido vira um registro com uid (que vai na ação), quem pediu, o quê e
// para onde; o andamento do agente chega pelo uid; o cancelamento é de quem pediu ou de um administrador.
func TestRegistroDasRestauracoes(t *testing.T) {
	e := newEnv(t)
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv1")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.65'")
	ctx := context.Background()
	now := time.Now().UTC()
	jid := int64(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "site", "agent_id": ag.ID, "paths": []string{"/srv"}, "keep": 3})["id"].(float64))
	e.api.Store.ApplyReport(ctx, store.Report{UID: "r0", JobID: jid, AgentID: ag.ID, Final: true, Status: "ok", StartedAt: now, FinishedAt: now,
		OutputName: "site-20261210-030000.tar.gz", SHA256: "abc", BytesOutput: 12345})
	r0, _ := e.api.Store.RunByUID(ctx, "r0")
	base := "/api/runs/" + itoa(int(r0.ID))

	out := adm.mustOK("POST", base+"/restore", map[string]any{"paths": []string{"/srv/a", "/srv/b"}, "target": "volta"})
	id := int64(out["restore_id"].(float64))
	a := e.hub.lastAct
	if a.ActionUid == "" || a.Size != 12345 {
		t.Fatalf("a ação leva o uid e o tamanho: %+v", a)
	}
	x, err := e.api.Store.RestoreByID(ctx, id)
	if err != nil || x.UID != a.ActionUid || x.Kind != store.RestoreFiles || x.Username == "" || !strings.Contains(x.What, "/srv/a") ||
		!strings.Contains(x.Destination, "restores/volta") || x.Status != "queued" || x.AgentName != "srv1" {
		t.Fatalf("registro: %+v %v", x, err)
	}
	// andamento e fim, como o agente informa
	if err := e.api.Store.ApplyRestore(ctx, ag.ID, x.UID, store.RestoreUpdate{State: "running", Phase: "restoring", Pct: 40,
		Progress: &store.Progress{Done: 4, Total: 10, Unit: "bytes"}, Lines: []store.RunLog{{At: now, Level: "info", Text: "gravando"}}}); err != nil {
		t.Fatal(err)
	}
	if err := e.api.Store.ApplyRestore(ctx, 9999, x.UID, store.RestoreUpdate{State: "ok"}); err != store.ErrNotFound {
		t.Fatalf("outro agente não muda a restauração: %v", err)
	}
	g := adm.mustOK("GET", "/api/restores/"+itoa(int(id)), nil)
	if rr := g["restore"].(map[string]any); rr["status"] != "running" || rr["phase"] != "restoring" || rr["progress_pct"].(float64) != 40 {
		t.Fatalf("andamento: %v", rr)
	}
	if logs := g["logs"].([]any); len(logs) != 2 || !strings.Contains(logs[0].(map[string]any)["text"].(string), "pedido por") {
		t.Fatalf("log: %v", logs)
	}
	// operador não cancela a de outro; o administrador cancela
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper9", "password": pw, "role": "operator"})
	o := e.client()
	o.mustOK("POST", "/api/login", map[string]string{"username": "oper9", "password": pw})
	if code, _ := o.do("POST", "/api/restores/"+itoa(int(id))+"/cancel", nil); code != 403 {
		t.Fatalf("operador cancelando a de outro: %d", code)
	}
	adm.mustOK("POST", "/api/restores/"+itoa(int(id))+"/cancel", nil)
	if x, _ = e.api.Store.RestoreByID(ctx, id); !x.CancelRequested {
		t.Fatal("o cancelamento deveria ficar registrado")
	}
	e.api.Store.ApplyRestore(ctx, ag.ID, x.UID, store.RestoreUpdate{State: "canceled", Message: "cancelado pelo usuário", Bytes: 4})
	if code, _ := adm.do("POST", "/api/restores/"+itoa(int(id))+"/cancel", nil); code != 409 {
		t.Fatalf("cancelar o que terminou: %d", code)
	}
	// extração e bancos também registram; o detalhe do backup conta
	adm.mustOK("POST", base+"/extract", map[string]any{"target": "inteiro"})
	if e.hub.lastAct.ActionUid == "" {
		t.Fatal("a extração leva o uid")
	}
	if n := adm.mustOK("GET", base, nil)["restores"].(float64); n != 2 {
		t.Fatalf("restaurações do backup: %v", n)
	}
	// agente offline: o registro é desfeito
	e.hub.offline = true
	if code, _ := adm.do("POST", base+"/restore", map[string]any{"paths": []string{"/srv/a"}, "target": "off"}); code != 409 {
		t.Fatalf("offline: %d", code)
	}
	e.hub.offline = false
	l := adm.mustOK("GET", "/api/restores?job="+itoa(int(jid)), nil)["restores"].([]any)
	if len(l) != 2 {
		t.Fatalf("lista: %d", len(l))
	}
	if l := adm.mustOK("GET", "/api/restores?status=canceled", nil)["restores"].([]any); len(l) != 1 {
		t.Fatalf("filtro de estado: %d", len(l))
	}
	if l := adm.mustOK("GET", "/api/restores?active=1", nil)["restores"].([]any); len(l) != 1 {
		t.Fatalf("em andamento: %d", len(l))
	}
	if code, _ := adm.do("GET", "/api/restores?status=xx", nil); code != 400 {
		t.Fatalf("estado inválido: %d", code)
	}
	// sem notícias do agente: some como falha
	e.api.Store.DB.Exec("UPDATE restores SET updated_at=updated_at - INTERVAL 1 HOUR WHERE status IN ('queued','running')")
	if n, _ := e.api.Store.FailStaleRestores(ctx, time.Now().Add(-10*time.Minute)); n != 1 {
		t.Fatalf("perdidas: %d", n)
	}
}

func TestRestaurarMikrotik(t *testing.T) {
	e := newEnv(t)
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-mt")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.65'")
	rt := map[string]any{"host": "10.0.0.1", "user": "coruja", "password": "s3nha", "export": true, "binary": true, "backup_password": "senha-backup-1", "host_key": "SHA256:abc"}
	jid := int64(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "sede", "agent_id": ag.ID, "kind": "mikrotik", "mikrotik": rt})["id"].(float64))
	ctx := context.Background()
	now := time.Now().UTC()
	e.api.Store.ApplyReport(ctx, store.Report{UID: "m0", JobID: jid, AgentID: ag.ID, Final: true, Status: "ok", StartedAt: now, FinishedAt: now, OutputName: "sede-20261210-030000.tar.gz", SHA256: "abc"})
	m0, _ := e.api.Store.RunByUID(ctx, "m0")
	base := "/api/runs/" + itoa(int(m0.ID))
	body := map[string]any{"file": "sede.backup", "mode": "backup_load", "confirm": "RESTAURAR"}

	if code, m := adm.do("POST", base+"/restore-mikrotik", map[string]any{"file": "sede.backup", "mode": "backup_load"}); code != 400 || !strings.Contains(m["error"].(string), "RESTAURAR") {
		t.Fatalf("sem confirmação: %d %v", code, m)
	}
	if code, _ := adm.do("POST", base+"/restore-mikrotik", map[string]any{"file": "../x", "mode": "backup_load", "confirm": "RESTAURAR"}); code != 400 {
		t.Fatalf("nome inválido: %d", code)
	}
	id := int64(adm.mustOK("POST", base+"/restore-mikrotik", body)["restore_id"].(float64))
	a := e.hub.lastAct
	if a.Kind != "restore_mikrotik" || a.Mikrotik == nil || a.Mikrotik.File != "sede.backup" || a.Mikrotik.Router != nil {
		t.Fatalf("ação: %+v", a)
	}
	if len(e.hub.watched) != 1 || !strings.HasPrefix(e.hub.watched[0], a.ActionUid+":") {
		t.Fatalf("o roteador do job tem a chave acompanhada: %v", e.hub.watched)
	}
	x, _ := e.api.Store.RestoreByID(ctx, id)
	if x.Kind != store.RestoreMikrotik || !strings.Contains(x.Destination, "10.0.0.1") {
		t.Fatalf("registro: %+v", x)
	}
	// outro roteador: exige a impressão digital; a senha não vai para o registro nem para a auditoria
	other := map[string]any{"file": "config.rsc", "mode": "reset_apply", "confirm": "RESTAURAR", "router": map[string]any{"other": true, "host": "10.0.0.2", "user": "admin", "password": "Senha-Do-Outro-9"}}
	if code, m := adm.do("POST", base+"/restore-mikrotik", other); code != 400 || !strings.Contains(m["error"].(string), "impressão digital") {
		t.Fatalf("outro sem impressão digital: %d %v", code, m)
	}
	other["router"].(map[string]any)["host_key"] = "SHA256:xyz"
	id2 := int64(adm.mustOK("POST", base+"/restore-mikrotik", other)["restore_id"].(float64))
	if r := e.hub.lastAct.Mikrotik.Router; r == nil || r.Host != "10.0.0.2" || r.HostKey != "SHA256:xyz" || r.Password != "Senha-Do-Outro-9" {
		t.Fatalf("outro roteador: %+v", r)
	}
	if len(e.hub.watched) != 1 {
		t.Fatal("outro roteador não muda a chave do job")
	}
	x2, _ := e.api.Store.RestoreByID(ctx, id2)
	var n int
	e.api.Store.DB.QueryRow("SELECT COUNT(*) FROM audit_log WHERE detail LIKE '%Senha-Do-Outro%'").Scan(&n)
	if strings.Contains(x2.Destination+x2.What, "Senha") || n != 0 {
		t.Fatal("a senha não pode ir para o registro nem para a auditoria")
	}
	// operador não restaura no roteador
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper9", "password": pw, "role": "operator"})
	o := e.client()
	o.mustOK("POST", "/api/login", map[string]string{"username": "oper9", "password": pw})
	if code, _ := o.do("POST", base+"/restore-mikrotik", body); code != 403 {
		t.Fatalf("operador: %d", code)
	}
	// lista dos arquivos e download de um deles
	e.hub.callOut = []byte(`{"members":[{"name":"config.rsc","size":10}]}`)
	o.mustOK("GET", base+"/members", nil)
	if c := e.hub.calls[len(e.hub.calls)-1]; !strings.HasPrefix(c, "archive_members:") {
		t.Fatalf("chamada: %s", c)
	}
	d := o.mustOK("POST", base+"/download", map[string]any{"paths": []string{"config.rsc"}})
	if !e.hub.lastAct.Members || d["restore_id"] == nil {
		t.Fatalf("download dos arquivos de dentro: %+v %v", e.hub.lastAct, d)
	}
	if code, _ := o.do("POST", base+"/download", map[string]any{"paths": []string{"../etc/passwd"}}); code != 400 {
		t.Fatalf("nome inválido no download: %d", code)
	}
}
