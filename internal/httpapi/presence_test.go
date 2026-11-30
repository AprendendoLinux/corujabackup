package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Página Restaurar: o Server cruza o histórico com o que o agente ainda tem e marca o backup apagado e as cadeias
// incompletas (o full sumiu: os incrementais dele não têm de onde ser restaurados).
func TestPresencaMarcaCadeiaIncompleta(t *testing.T) {
	e := newEnv(t)
	c := setupAdmin(e)
	a := newAgent(t, e, "srv")
	if err := e.api.Store.TouchAgent(context.Background(), a.ID, "srv", "linux", "amd64", "0.0.37", false, "10.0.0.2"); err != nil {
		t.Fatal(err)
	}
	id := int(c.mustOK("POST", "/api/jobs", map[string]any{"name": "Site", "agent_id": a.ID, "paths": []string{"/srv"}, "backup_mode": "incremental"})["id"].(float64))
	ctx := context.Background()
	now := time.Now().UTC()
	runID := map[string]int64{}
	for i, n := range []string{
		"srv_site_2026-11-23_03h-00m-00s.tar.gz",     // full (apagado à mão)
		"srv_site_2026-11-24_03h-00m-00s_inc.tar.gz", // cadeia incompleta
		"srv_site_2026-11-25_03h-00m-00s_inc.tar.gz", // cadeia incompleta
		"srv_site_2026-11-26_03h-00m-00s.tar.gz",     // full novo: ok
		"srv_site_2026-11-27_03h-00m-00s_inc.tar.gz", // ok
		"srv_site_2026-11-28_03h-00m-00s_inc.tar.gz", // o próprio arquivo apagado
	} {
		uid := "u" + itoa(i)
		kind := "full"
		if strings.Contains(n, "_inc") {
			kind = "incremental"
		}
		if err := e.api.Store.ApplyReport(ctx, store.Report{UID: uid, JobID: int64(id), AgentID: a.ID, Final: true, Status: "ok", StartedAt: now, FinishedAt: now,
			OutputName: n, SHA256: strings.Repeat("a", 64), BackupKind: kind}); err != nil {
			t.Fatal(err)
		}
		run, _ := e.api.Store.RunByUID(ctx, uid)
		runID[n] = run.ID
	}
	have := []string{"srv_site_2026-11-24_03h-00m-00s_inc.tar.gz", "srv_site_2026-11-25_03h-00m-00s_inc.tar.gz",
		"srv_site_2026-11-26_03h-00m-00s.tar.gz", "srv_site_2026-11-27_03h-00m-00s_inc.tar.gz"}
	e.hub.callOut, _ = json.Marshal(agentcore.BackupFilesResult{Local: have, Dest: []string{}})
	r := c.mustOK("GET", "/api/jobs/"+itoa(id)+"/presence", nil)
	if r["checked"] != true || r["problems"].(float64) != 4 || e.hub.calls[len(e.hub.calls)-1] != `backup_files:{"job_id":`+itoa(id)+`}` {
		t.Fatalf("%v %v", r, e.hub.calls)
	}
	runs := r["runs"].(map[string]any)
	st := func(n string) map[string]any { return runs[itoa(int(runID[n]))].(map[string]any) }
	for n, want := range map[string]string{
		"srv_site_2026-11-23_03h-00m-00s.tar.gz": "missing", "srv_site_2026-11-24_03h-00m-00s_inc.tar.gz": "broken",
		"srv_site_2026-11-25_03h-00m-00s_inc.tar.gz": "broken", "srv_site_2026-11-26_03h-00m-00s.tar.gz": "ok",
		"srv_site_2026-11-27_03h-00m-00s_inc.tar.gz": "ok", "srv_site_2026-11-28_03h-00m-00s_inc.tar.gz": "missing",
	} {
		if st(n)["state"] != want {
			t.Errorf("%s: %v (esperado %s)", n, st(n), want)
		}
	}
	if m := st("srv_site_2026-11-25_03h-00m-00s_inc.tar.gz")["missing"].([]any); len(m) != 1 || m[0] != "srv_site_2026-11-23_03h-00m-00s.tar.gz" {
		t.Fatalf("a peça que falta é o full: %v", m)
	}
	// um lugar sem resposta (storage fora do ar): nada é marcado, e a página diz por quê
	e.hub.callOut, _ = json.Marshal(agentcore.BackupFilesResult{Local: have, HasDest: true, DestError: "conexão recusada"})
	r = c.mustOK("GET", "/api/jobs/"+itoa(id)+"/presence", nil)
	if r["checked"] != false || len(r["runs"].(map[string]any)) != 0 || !strings.Contains(r["errors"].([]any)[0].(string), "conexão recusada") {
		t.Fatalf("sem conferir tudo não pode marcar: %v", r)
	}
	// agente offline ou antigo
	e.hub.callOut, e.hub.callErr = nil, agentsrv.ErrOffline
	r = c.mustOK("GET", "/api/jobs/"+itoa(id)+"/presence", nil)
	if r["checked"] != false || !strings.Contains(r["errors"].([]any)[0].(string), "offline") {
		t.Fatalf("%v", r)
	}
}
