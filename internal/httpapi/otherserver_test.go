package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Restaurar em outro servidor (0.0.65): só administrador, só job com storage, só agente 0.0.65; a ação leva a spec do
// job de origem, a autorização (grant) fica registrada e a auditoria diz onde.
func TestRestaurarEmOutroServidor(t *testing.T) {
	e := newEnv(t)
	e.api.Clouds = &fakeClouds{}
	adm := setupAdmin(e)
	src := newAgent(t, e, "morto")
	dst := newAgent(t, e, "novo")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.65'")
	cid := addCloud(t, e, "Nuvem O", "connected")
	ctx := context.Background()
	now := time.Now().UTC()
	jid := int64(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "site", "agent_id": src.ID, "paths": []string{"/srv"}, "cloud_account_id": cid, "cloud_keep": 3, "keep": 1})["id"].(float64))
	e.api.Store.ApplyReport(ctx, store.Report{UID: "o0", JobID: jid, AgentID: src.ID, Final: true, Status: "ok", StartedAt: now, FinishedAt: now, OutputName: "site-20261210-030000.tar.gz", SHA256: "abc"})
	r0, _ := e.api.Store.RunByUID(ctx, "o0")
	base := "/api/runs/" + itoa(int(r0.ID))
	q := "?agent=" + itoa(int(dst.ID))

	adm.mustOK("POST", base+"/restore"+q, map[string]any{"paths": []string{"/srv"}, "target": "de-morto"})
	a := e.hub.lastAct
	if a.Kind != "restore_files" || a.SourceJob == nil || a.SourceJob.JobId != jid || a.Subdir != "restaurar-de-outros/job-"+itoa(int(jid)) || a.Target != "de-morto" {
		t.Fatalf("ação em outro servidor: %+v", a)
	}
	if want := itoa(int(dst.ID)) + ":" + itoa(int(jid)) + ":"; len(e.hub.grants) == 0 || !strings.HasPrefix(e.hub.grants[len(e.hub.grants)-1], want) {
		t.Fatalf("autorização: %v", e.hub.grants)
	}
	// 0.0.91: de Linux para Windows, o local original não existe (C/... viraria /C no Linux e o contrário)
	e.api.Store.DB.Exec("UPDATE agents SET os='windows' WHERE id=?", dst.ID)
	if code, m := adm.do("POST", base+"/restore"+q, map[string]any{"paths": []string{"/srv"}, "original": true}); code != 400 || !strings.Contains(m["error"].(string), "Windows") {
		t.Fatalf("local original entre Linux e Windows: %d %v", code, m)
	}
	adm.mustOK("POST", base+"/restore"+q, map[string]any{"paths": []string{"/srv"}, "target": "no-windows"}) // numa pasta, vale
	e.api.Store.DB.Exec("UPDATE agents SET os='linux' WHERE id=?", dst.ID)
	// o mesmo servidor do job: restauração normal, sem spec
	adm.mustOK("POST", base+"/restore?agent="+itoa(int(src.ID)), map[string]any{"paths": []string{"/srv"}, "target": "normal"})
	if e.hub.lastAct.SourceJob != nil {
		t.Fatal("no próprio servidor a ação não leva a spec")
	}
	// operador não escolhe outro servidor
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper9", "password": pw, "role": "operator"})
	o := e.client()
	o.mustOK("POST", "/api/login", map[string]string{"username": "oper9", "password": pw})
	if code, _ := o.do("POST", base+"/restore"+q, map[string]any{"paths": []string{"/srv"}, "target": "x"}); code != 403 {
		t.Fatalf("operador: %d", code)
	}
	if code, _ := o.do("GET", "/api/jobs/"+itoa(int(jid))+"/versions?path=/srv/a"+strings.Replace(q, "?", "&", 1), nil); code != 403 {
		t.Fatalf("operador nas versões por outro servidor: %d", code)
	}
	// agente antigo
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.64' WHERE id=?", dst.ID)
	if code, m := adm.do("POST", base+"/restore"+q, map[string]any{"paths": []string{"/srv"}, "target": "y"}); code != 422 || !strings.Contains(m["error"].(string), "0.0.65") {
		t.Fatalf("agente antigo: %d %v", code, m)
	}
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.65' WHERE id=?", dst.ID)
	// agente inexistente
	if code, _ := adm.do("POST", base+"/restore?agent=99999", map[string]any{"paths": []string{"/srv"}, "target": "y"}); code != 404 && code != 400 {
		t.Fatalf("agente inexistente: %d", code)
	}
	// job sem storage: só o servidor dele tem os arquivos
	lj := int64(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "local", "agent_id": src.ID, "paths": []string{"/srv"}, "keep": 3})["id"].(float64))
	e.api.Store.ApplyReport(ctx, store.Report{UID: "l0", JobID: lj, AgentID: src.ID, Final: true, Status: "ok", StartedAt: now, FinishedAt: now, OutputName: "local-20261210-030000.tar.gz", SHA256: "x"})
	l0, _ := e.api.Store.RunByUID(ctx, "l0")
	if code, m := adm.do("POST", "/api/runs/"+itoa(int(l0.ID))+"/restore"+q, map[string]any{"paths": []string{"/srv"}, "target": "z"}); code != 409 || !strings.Contains(m["error"].(string), "storage") {
		t.Fatalf("job sem storage: %d %v", code, m)
	}
	// auditoria diz onde
	found := false
	for _, x := range adm.mustOK("GET", "/api/audit", nil)["entries"].([]any) {
		if m := x.(map[string]any); m["action"] == "run.restore_files" && strings.Contains(m["detail"].(string), "novo") {
			found = true
		}
	}
	if !found {
		t.Fatal("a auditoria deveria dizer em qual servidor")
	}
}

func TestRestaurarBancoEmOutroDestino(t *testing.T) {
	e := newEnv(t)
	e.api.Clouds = &fakeClouds{}
	adm := setupAdmin(e)
	src := newAgent(t, e, "db-morto")
	dst := newAgent(t, e, "db-novo")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.65'")
	cid := addCloud(t, e, "Nuvem B", "connected")
	jid := int64(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "bancos", "agent_id": src.ID, "kind": "database", "keep": 1, "cloud_account_id": cid, "cloud_keep": 3,
		"db": map[string]any{"engine": "mysql", "mode": "docker", "container": "db1", "user": "root", "password": "x"}})["id"].(float64))
	ctx := context.Background()
	now := time.Now().UTC()
	e.api.Store.ApplyReport(ctx, store.Report{UID: "b0", JobID: jid, AgentID: src.ID, Final: true, Status: "ok", StartedAt: now, FinishedAt: now, OutputName: "bancos-20261210-030000.tar.gz", SHA256: "x"})
	r0, _ := e.api.Store.RunByUID(ctx, "b0")
	base := "/api/runs/" + itoa(int(r0.ID)) + "/restore-db"
	q := "?agent=" + itoa(int(dst.ID))
	dbs := []map[string]string{{"source": "app", "target": "app"}}

	// noutro servidor, sem dizer onde: recusa (o banco do job é do servidor perdido)
	if code, _ := adm.do("POST", base+q, map[string]any{"databases": dbs}); code != 400 {
		t.Fatalf("outro servidor sem destino: %d", code)
	}
	// banco existente: o mesmo nome é permitido (é outro servidor); o motor é o do backup
	adm.mustOK("POST", base+q, map[string]any{"databases": dbs, "dest": map[string]any{"mode": "existing", "db": map[string]any{"engine": "postgres", "mode": "docker", "container": "mysql-novo", "user": "root", "password": "segredo"}}})
	a := e.hub.lastAct
	if a.DbTarget == nil || a.DbTarget.Mode != "existing" || a.DbTarget.Db.Engine != "mysql" || a.DbTarget.Db.Container != "mysql-novo" || a.SourceJob == nil {
		t.Fatalf("destino existente: %+v", a)
	}
	// servidor novo
	nc := map[string]any{"mode": "new_container", "name": "mysql-restaurado", "port": 3307, "password": "senha-com-doze"}
	adm.mustOK("POST", base+q, map[string]any{"databases": dbs, "dest": nc})
	if t2 := e.hub.lastAct.DbTarget; t2.Mode != "new_container" || t2.ContainerName != "mysql-restaurado" || t2.Port != 3307 || t2.Password != "senha-com-doze" {
		t.Fatalf("servidor novo: %+v", t2)
	}
	for _, bad := range []map[string]any{
		{"mode": "new_container", "name": "x y", "password": "senha-com-doze"},
		{"mode": "new_container", "name": "novo", "password": "curta"},
		{"mode": "new_container", "name": "novo", "password": "senha-com-doze", "port": 70000},
		{"mode": "new_container", "name": "novo", "password": "senha-com-doze", "image": "mysql;rm"},
		{"mode": "dump_dir", "folder": "../fora"},
		{"mode": "estranho"},
	} {
		if code, _ := adm.do("POST", base+q, map[string]any{"databases": dbs, "dest": bad}); code != 400 {
			t.Fatalf("%v deveria dar 400: %d", bad, code)
		}
	}
	// a senha do servidor novo não vai para a auditoria
	for _, x := range adm.mustOK("GET", "/api/audit", nil)["entries"].([]any) {
		if strings.Contains(x.(map[string]any)["detail"].(string), "senha-com-doze") || strings.Contains(x.(map[string]any)["detail"].(string), "segredo") {
			t.Fatal("senha na auditoria")
		}
	}
	// só os arquivos do dump
	adm.mustOK("POST", base+q, map[string]any{"databases": dbs, "dest": map[string]any{"mode": "dump_dir", "folder": "dumps-1"}})
	if t3 := e.hub.lastAct.DbTarget; t3.Mode != "dump_dir" || e.hub.lastAct.Target != "dumps-1" {
		t.Fatalf("dump: %+v %q", t3, e.hub.lastAct.Target)
	}
	// operador: não cria servidor novo
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper9", "password": pw, "role": "operator"})
	o := e.client()
	o.mustOK("POST", "/api/login", map[string]string{"username": "oper9", "password": pw})
	if code, _ := o.do("POST", base, map[string]any{"databases": dbs, "dest": nc}); code != 403 {
		t.Fatalf("operador criando servidor: %d", code)
	}
	// baixar o dump
	m := adm.mustOK("POST", "/api/runs/"+itoa(int(r0.ID))+"/download"+q, map[string]any{"paths": []string{"app", "loja"}, "zip": true})
	if a := e.hub.lastAct; !a.DbDumps || a.SourceJob == nil || strings.Join(a.Paths, ",") != "app,loja" || m["url"] == nil {
		t.Fatalf("download do dump: %+v %v", a, m)
	}
	if code, _ := adm.do("POST", "/api/runs/"+itoa(int(r0.ID))+"/download", map[string]any{"paths": []string{"x; drop"}}); code != 400 {
		t.Fatalf("nome de banco inválido no download: %d", code)
	}
}
