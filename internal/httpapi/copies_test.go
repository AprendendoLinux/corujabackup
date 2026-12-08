package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Vários storages por job (0.0.47): as cópias são validadas como o storage principal, gravadas com o job, mantidas
// quando o PATCH não as traz, aparecem na lista, protegem o storage contra exclusão e registram o resultado de cada
// execução.
func TestCopiasEmOutrosStorages(t *testing.T) {
	e := newEnv(t)
	fc := &fakeClouds{dests: map[int64]*netdest.Config{}}
	e.api.Clouds = fc
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-copias")
	ctx := context.Background()
	nfs := addCloud(t, e, "nfs", "connected")
	fc.dests[nfs] = &netdest.Config{Type: netdest.TypeNFS, Host: "10.0.0.9", Export: "/srv/nfs"}
	od := addCloud(t, e, "od", "connected")
	pend := addCloud(t, e, "pendente", "pending")
	job := func(m map[string]any) map[string]any {
		out := map[string]any{"name": "site", "agent_id": ag.ID, "paths": []string{"/srv"}, "keep": 0, "cloud_account_id": nfs, "cloud_keep": 5}
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	cp := func(acc int64, folder string) map[string]any {
		return map[string]any{"cloud_account_id": acc, "cloud_folder": folder, "cloud_keep": 3}
	}
	bad := func(body map[string]any, want string) {
		t.Helper()
		if code, m := adm.do("POST", "/api/jobs", body); code != 400 || !strings.Contains(m["error"].(string), want) {
			t.Fatalf("esperava 400 com %q: %d %v", want, code, m)
		}
	}

	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.46' WHERE id=?", ag.ID)
	bad(job(map[string]any{"copies": []any{cp(od, "")}}), "0.0.47")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.47-dev' WHERE id=?", ag.ID)
	bad(job(map[string]any{"copies": []any{cp(pend, "")}}), "não está conectado")
	bad(job(map[string]any{"copies": []any{map[string]any{"cloud_account_id": od}}}), "retenção")
	bad(job(map[string]any{"copies": []any{cp(nfs, "")}}), "mesmo lugar do storage principal")
	bad(job(map[string]any{"copies": []any{cp(od, "a"), cp(od, "a")}}), "as cópias 1 e 2")
	bad(job(map[string]any{"copies": []any{cp(od, "a"), cp(od, "b"), cp(od, "c"), cp(od, "d")}}), "no máximo 3")
	bad(job(map[string]any{"format": "dir", "copies": []any{cp(od, "")}}), "formato .tar.gz")
	bad(job(map[string]any{"cloud_direct": true, "copies": []any{cp(od, "")}}), "gravação direta")
	bad(map[string]any{"name": "sem", "agent_id": ag.ID, "paths": []string{"/srv"}, "copies": []any{cp(od, "")}}, "storage principal")

	jid := int64(adm.mustOK("POST", "/api/jobs", job(map[string]any{"copies": []any{cp(od, ""), cp(nfs, "outra")}}))["id"].(float64))
	j, _ := e.api.Store.GetJob(ctx, jid)
	list, _ := e.api.Store.JobCopies(ctx, jid)
	if len(list) != 2 || list[0].CloudAccountID != od || list[0].CloudFolder != "Coruja Backup/srv-copias/site" || list[1].CloudFolder != "outra" || list[1].CloudKeep != 3 {
		t.Fatalf("cópias gravadas: %+v", list)
	}
	if j.Keep != 0 {
		t.Fatalf("job: %+v", j)
	}
	// o PATCH sem "copies" mantém as cópias (com os mesmos ids)
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(jid)), map[string]any{"keep": 2})
	if again, _ := e.api.Store.JobCopies(ctx, jid); len(again) != 2 || again[0].ID != list[0].ID {
		t.Fatalf("o PATCH sem cópias deveria mantê-las: %+v", again)
	}
	// a lista de jobs mostra as cópias
	jobs := adm.mustOK("GET", "/api/jobs", nil)["jobs"].([]any)
	if cs := jobs[0].(map[string]any)["copies"].([]any); len(cs) != 2 {
		t.Fatalf("lista: %v", cs)
	}
	// o storage de uma cópia não pode ser excluído
	if code, _ := adm.do("DELETE", "/api/clouds/"+itoa(int(od)), nil); code == 200 {
		t.Fatal("o storage usado por uma cópia não deveria ser excluído")
	}
	// passar o job para o formato em pasta sem tirar as cópias é recusado
	if code, m := adm.do("PATCH", "/api/jobs/"+itoa(int(jid)), map[string]any{"format": "dir"}); code != 400 || !strings.Contains(m["error"].(string), ".tar.gz") {
		t.Fatalf("pasta com cópias: %d %v", code, m)
	}
	// uma cópia de outro job não entra
	other := int64(adm.mustOK("POST", "/api/jobs", job(map[string]any{"name": "outro", "copies": []any{cp(od, "x")}}))["id"].(float64))
	ol, _ := e.api.Store.JobCopies(ctx, other)
	if code, _ := adm.do("PATCH", "/api/jobs/"+itoa(int(jid)), map[string]any{"copies": []any{map[string]any{"id": ol[0].ID, "cloud_account_id": od, "cloud_folder": "y", "cloud_keep": 3}}}); code != 400 {
		t.Fatalf("cópia de outro job: %d", code)
	}

	// o resultado das cópias fica na execução (com o storage em que cada uma foi gravada)
	now := time.Now().UTC()
	e.api.Store.ApplyReport(ctx, store.Report{UID: "c1", JobID: jid, AgentID: ag.ID, Final: true, Status: "warning", StartedAt: now, FinishedAt: now, OutputName: "site.tar.gz", CloudStatus: "ok",
		Copies: []store.RunCopy{{CopyID: list[0].ID, Status: "ok", Path: "Coruja Backup/srv-copias/site/site.tar.gz", VerifiedBy: "quickxor"}, {CopyID: list[1].ID, Status: "failed", Error: "sem espaço"}, {CopyID: 999999, Status: "ok"}}})
	run, _ := e.api.Store.RunByUID(ctx, "c1")
	got := adm.mustOK("GET", "/api/runs/"+itoa(int(run.ID)), nil)["copies"].([]any)
	if len(got) != 2 {
		t.Fatalf("cópias da execução (a desconhecida fica de fora): %v", got)
	}
	if c0 := got[0].(map[string]any); c0["label"] != "od" || c0["status"] != "ok" || int64(c0["cloud_account_id"].(float64)) != od {
		t.Fatalf("cópia 1: %v", c0)
	}
	if c1 := got[1].(map[string]any); c1["status"] != "failed" || c1["error"] != "sem espaço" {
		t.Fatalf("cópia 2: %v", c1)
	}
	if rc, err := e.api.Store.RunCopyByOutput(ctx, jid, list[0].ID, "site.tar.gz"); err != nil || rc.AccountID != od || rc.Status != "ok" {
		t.Fatalf("RunCopyByOutput: %+v %v", rc, err)
	}

	// [] remove todas; aí o storage pode sair
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(jid)), map[string]any{"copies": []any{}})
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(other)), map[string]any{"copies": []any{}})
	if left, _ := e.api.Store.JobCopies(ctx, jid); len(left) != 0 {
		t.Fatalf("deveriam ter saído: %+v", left)
	}
	if n, _ := e.api.Store.JobsUsingCloud(ctx, od); n != 0 {
		t.Fatalf("o storage não deveria estar mais em uso: %d", n)
	}
}

// Página Restaurar e download com cópias: um backup que sumiu do principal mas está numa cópia continua restaurável
// (cópias na nuvem o Server lista; as de rede, o agente), e o download pelo navegador busca na cópia.
func TestCopiasNaRestauracaoENoDownload(t *testing.T) {
	e := newEnv(t)
	fc := &fakeClouds{dests: map[int64]*netdest.Config{}, filesBy: map[int64][]string{}, missing: map[int64]bool{}}
	e.api.Clouds = fc
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.47' WHERE id=?", ag.ID)
	ctx := context.Background()
	od, gd, nas := addCloud(t, e, "od", "connected"), addCloud(t, e, "gd", "connected"), addCloud(t, e, "nas", "connected")
	fc.dests[nas] = &netdest.Config{Type: netdest.TypeNFS, Host: "10.0.0.9", Export: "/srv/nfs"}
	jid := int64(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "site", "agent_id": ag.ID, "paths": []string{"/srv"}, "keep": 0, "cloud_account_id": od, "cloud_keep": 5,
		"copies": []any{map[string]any{"cloud_account_id": gd, "cloud_keep": 5}, map[string]any{"cloud_account_id": nas, "cloud_keep": 5}}})["id"].(float64))
	list, _ := e.api.Store.JobCopies(ctx, jid)
	now := time.Now().UTC()
	names := []string{"srv_site_2026-11-26_03h-00m-00s.tar.gz", "srv_site_2026-11-27_03h-00m-00s.tar.gz", "srv_site_2026-11-28_03h-00m-00s.tar.gz"}
	runID := map[string]int64{}
	for i, n := range names {
		uid := "c" + itoa(i)
		e.api.Store.ApplyReport(ctx, store.Report{UID: uid, JobID: jid, AgentID: ag.ID, Final: true, Status: "ok", StartedAt: now, FinishedAt: now, OutputName: n,
			CloudStatus: "ok", CloudPath: "pasta/" + n, Copies: []store.RunCopy{{CopyID: list[0].ID, Status: "ok", Path: "copia/" + n}, {CopyID: list[1].ID, Status: "ok", Path: "nas/" + n}}})
		run, _ := e.api.Store.RunByUID(ctx, uid)
		runID[n] = run.ID
	}
	// principal: só o 1º; cópia no Google Drive: o 2º; cópia no NAS (listada pelo agente): nenhum
	fc.filesBy[od], fc.filesBy[gd] = names[:1], names[1:2]
	e.hub.callOut, _ = json.Marshal(agentcore.BackupFilesResult{Local: []string{}, Dest: []string{}, Copies: []agentcore.CopyFiles{{CopyID: list[1].ID, Label: "nas", Files: []string{}}}})
	r := adm.mustOK("GET", "/api/jobs/"+itoa(int(jid))+"/presence", nil)
	if r["checked"] != true || r["problems"].(float64) != 1 {
		t.Fatalf("presença: %v", r)
	}
	where := strings.Join(func() (o []string) {
		for _, w := range r["where"].([]any) {
			o = append(o, w.(string))
		}
		return
	}(), ", ")
	if !strings.Contains(where, "cópia em gd") || !strings.Contains(where, "cópia em nas") {
		t.Fatalf("onde: %s", where)
	}
	runs := r["runs"].(map[string]any)
	for i, want := range []string{"ok", "ok", "missing"} {
		if got := runs[itoa(int(runID[names[i]]))].(map[string]any)["state"]; got != want {
			t.Fatalf("%s: %v (esperava %s)", names[i], got, want)
		}
	}
	// cópia de rede sem resposta: não dá para afirmar nada
	e.hub.callOut, _ = json.Marshal(agentcore.BackupFilesResult{Local: []string{}, Copies: []agentcore.CopyFiles{{CopyID: list[1].ID, Label: "nas", Error: "sem rota"}}})
	if r := adm.mustOK("GET", "/api/jobs/"+itoa(int(jid))+"/presence", nil); r["checked"] != false {
		t.Fatalf("com uma cópia sem resposta, nada é marcado: %v", r)
	}

	// download: o principal não tem mais o arquivo => vem da cópia no Google Drive; ?copy= escolhe a cópia
	fc.missing[od] = true
	get := func(q string) int {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/runs/"+itoa(int(runID[names[1]]))+"/download"+q, nil)
		resp, err := adm.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	fc.opened = nil
	if code := get(""); code != 200 || len(fc.opened) != 2 || fc.opened[0] != od || fc.opened[1] != gd {
		t.Fatalf("download com fallback: %d %v", code, fc.opened)
	}
	fc.opened = nil
	if code := get("?copy=" + itoa(int(list[0].ID))); code != 200 || len(fc.opened) != 1 || fc.opened[0] != gd {
		t.Fatalf("download da cópia: %d %v", code, fc.opened)
	}
	if code := get("?copy=" + itoa(int(list[1].ID))); code != 409 {
		t.Fatalf("a cópia de rede não baixa pelo navegador: %d", code)
	}

	// reenvio: à cópia (o agente só apaga o arquivo se tudo o mais estiver conferido) e recusa a já conferida
	e.api.Store.DB.Exec("UPDATE run_copies SET status='failed' WHERE copy_id=? AND run_id=?", list[0].ID, runID[names[2]])
	adm.mustOK("POST", "/api/runs/"+itoa(int(runID[names[2]]))+"/reupload?copy="+itoa(int(list[0].ID)), nil)
	if act := e.hub.actions[len(e.hub.actions)-1]; act.CopyId != list[0].ID || !act.RemoveLocal || act.Kind != "reupload" {
		t.Fatalf("ação: %+v", act)
	}
	e.api.Store.DB.Exec("UPDATE run_copies SET status='failed' WHERE copy_id=? AND run_id=?", list[1].ID, runID[names[2]])
	adm.mustOK("POST", "/api/runs/"+itoa(int(runID[names[2]]))+"/reupload?copy="+itoa(int(list[0].ID)), nil)
	if act := e.hub.actions[len(e.hub.actions)-1]; act.RemoveLocal {
		t.Fatal("com outra cópia faltando, o arquivo do agente não pode sair")
	}
	if code, _ := adm.do("POST", "/api/runs/"+itoa(int(runID[names[1]]))+"/reupload?copy="+itoa(int(list[0].ID)), nil); code != 409 {
		t.Fatalf("cópia já conferida: %d", code)
	}
	// o detalhe da execução marca a cópia de rede e não lista pendentes
	d := adm.mustOK("GET", "/api/runs/"+itoa(int(runID[names[1]])), nil)
	if cs := d["copies"].([]any); len(cs) != 2 || cs[0].(map[string]any)["net"] != false || cs[1].(map[string]any)["net"] != true || d["pending_copies"] != nil {
		t.Fatalf("detalhe: %v", d)
	}
	h := adm.mustOK("GET", "/api/runs?job_id="+itoa(int(jid)), nil)["runs"].([]any)
	if x := h[0].(map[string]any); x["copies_total"].(float64) != 2 || x["copies_ok"].(float64) != 0 {
		t.Fatalf("histórico: %v", x)
	}
}

// Storage por etapa e cópias por etapa (0.0.58): num job com várias etapas, cada etapa usa o storage padrão (o do
// principal), outro storage ou nenhum; cada cópia vale para as etapas escolhidas (ou todas).
func TestStorageECopiasPorEtapa(t *testing.T) {
	e := newEnv(t)
	fc := &fakeClouds{dests: map[int64]*netdest.Config{}}
	e.api.Clouds = fc
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-etapas")
	ctx := context.Background()
	st := e.api.Store
	st.DB.Exec("UPDATE agents SET agent_version='0.0.57' WHERE id=?", ag.ID)
	nfs := addCloud(t, e, "nfs", "connected")
	fc.dests[nfs] = &netdest.Config{Type: netdest.TypeNFS, Host: "10.0.0.9", Export: "/srv/nfs"}
	od := addCloud(t, e, "od", "connected")
	gd := addCloud(t, e, "gd", "connected")
	cp := func(acc int64, folder string, steps ...string) map[string]any {
		return map[string]any{"cloud_account_id": acc, "cloud_folder": folder, "cloud_keep": 3, "steps": steps}
	}
	steps := func(bStorage map[string]any) []any {
		return []any{
			map[string]any{"label": "Arquivos", "kind": "files", "paths": []string{"/srv"}},
			map[string]any{"label": "Bancos", "kind": "files", "paths": []string{"/var/lib/dumps"}, "storage": bStorage},
			map[string]any{"label": "Local", "kind": "files", "paths": []string{"/etc"}, "storage": map[string]any{"own": true, "cloud_account_id": 0}},
		}
	}
	own := map[string]any{"own": true, "cloud_account_id": od, "cloud_folder": "bancos", "cloud_keep": 4}
	body := func(copies ...any) map[string]any {
		return map[string]any{"name": "Servidor", "agent_id": ag.ID, "kind": "group", "cron": "10 0 * * *", "keep": 2,
			"cloud_account_id": nfs, "cloud_keep": 5, "steps": steps(own), "copies": copies}
	}
	bad := func(b map[string]any, want string) {
		t.Helper()
		if code, m := adm.do("POST", "/api/jobs", b); code != 400 || !strings.Contains(m["error"].(string), want) {
			t.Fatalf("esperava 400 com %q: %d %v", want, code, m)
		}
	}
	bad(body(cp(gd, "x", "Local")), "não tem storage")
	bad(body(cp(gd, "x", "Nenhuma")), "não existe")
	bad(body(cp(od, "bancos", "Bancos")), "mesmo lugar do storage da etapa \"Bancos\"")
	bad(body(cp(nfs, "", "Arquivos")), "mesmo lugar do storage da etapa \"Arquivos\"")

	pid := int64(adm.mustOK("POST", "/api/jobs", body(cp(gd, "copia", "Arquivos"), cp(od, "tudo")))["id"].(float64))
	s, _ := st.JobSteps(ctx, pid)
	if len(s) != 3 {
		t.Fatalf("etapas: %+v", s)
	}
	a, b, l := s[0], s[1], s[2]
	if a.OwnStorage || a.CloudAccountID == nil || *a.CloudAccountID != nfs || a.CloudKeep != 5 {
		t.Fatalf("etapa no padrão: %+v", a)
	}
	if !b.OwnStorage || b.CloudAccountID == nil || *b.CloudAccountID != od || b.CloudFolder != "bancos" || b.CloudKeep != 4 {
		t.Fatalf("etapa com storage próprio: %+v", b)
	}
	if !l.OwnStorage || l.CloudAccountID != nil {
		t.Fatalf("etapa sem storage: %+v", l)
	}
	list, _ := st.JobCopies(ctx, pid)
	if len(list) != 2 || len(list[0].Steps) != 1 || list[0].Steps[0] != a.ID || len(list[1].Steps) != 0 {
		t.Fatalf("cópias: %+v", list)
	}
	// cada etapa recebe só as cópias dela (a "todas" vale para as que têm storage; a etapa sem storage não envia nada)
	for _, c := range []struct {
		j    store.Job
		want int
	}{{a, 2}, {b, 1}} {
		if got, _ := st.CopiesOf(ctx, &c.j); len(got) != c.want {
			t.Fatalf("cópias da etapa %s: %+v", c.j.StepLabel, got)
		}
	}

	// trocar o storage padrão: a etapa no padrão acompanha; a com storage próprio fica como está
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(pid)), map[string]any{"cloud_account_id": gd, "cloud_keep": 6, "copies": []any{cp(od, "tudo")}})
	s, _ = st.JobSteps(ctx, pid)
	if *s[0].CloudAccountID != gd || s[0].CloudKeep != 6 || *s[1].CloudAccountID != od || s[1].CloudFolder != "bancos" || s[2].CloudAccountID != nil {
		t.Fatalf("depois de trocar o padrão: %+v", s)
	}
	// etapas reenviadas sem "storage" mantêm o que tinham; "own": false volta ao padrão
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(pid)), map[string]any{"steps": []any{
		map[string]any{"id": a.ID, "label": "Arquivos", "paths": []string{"/srv"}},
		map[string]any{"id": b.ID, "label": "Bancos", "paths": []string{"/var/lib/dumps"}},
		map[string]any{"id": l.ID, "label": "Local", "paths": []string{"/etc"}, "storage": map[string]any{"own": false}},
	}})
	s, _ = st.JobSteps(ctx, pid)
	if !s[1].OwnStorage || *s[1].CloudAccountID != od || s[2].OwnStorage || s[2].CloudAccountID == nil || *s[2].CloudAccountID != gd {
		t.Fatalf("manter e voltar ao padrão: %+v", s)
	}
	// a cópia de uma etapa removida sai junto (as de "todas" ficam)
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(pid)), map[string]any{"copies": []any{cp(od, "tudo"), cp(nfs, "so-arquivos", "Arquivos")}})
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(pid)), map[string]any{"steps": []any{
		map[string]any{"id": b.ID, "label": "Bancos", "paths": []string{"/var/lib/dumps"}},
	}})
	if left, _ := st.JobCopies(ctx, pid); len(left) != 1 || left[0].CloudFolder != "tudo" {
		t.Fatalf("cópias depois de remover a etapa: %+v", left)
	}
	// a lista de jobs mostra o storage próprio e as etapas de cada cópia
	jobs := adm.mustOK("GET", "/api/jobs", nil)["jobs"].([]any)
	var seenOwn bool
	for _, x := range jobs {
		if m := x.(map[string]any); m["own_storage"] == true {
			seenOwn = true
		}
	}
	if !seenOwn {
		t.Fatalf("a lista deveria mostrar own_storage: %v", jobs)
	}
	_ = json.Marshal
	_ = io.EOF
	_ = http.MethodGet
	_ = agentcore.CheckLocalDir
}
