package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/testutil"
)

// O caso do tokio (0.0.80): a execução do job com etapas não envia nada sozinha, então o Histórico dizia "só no
// agente" mesmo com todas as etapas no storage e conferidas. A linha do principal agora resume o storage das etapas.
func TestStorageDasEtapasNaLinhaDoPrincipal(t *testing.T) {
	st := store.New(testutil.DB(t))
	ctx := context.Background()
	h := auth.SHA256Hex("tok-st-etapas")
	st.CreateEnrollToken(ctx, h, "tokio", 0, time.Now().UTC().Add(time.Hour))
	a, err := st.Enroll(ctx, h, "tokio", "linux", "amd64", "0.0.79", "10.0.0.9", auth.SHA256Hex("c"))
	if err != nil {
		t.Fatal(err)
	}
	mk := func(j *store.Job) int64 {
		t.Helper()
		j.AgentID, j.Enabled, j.Timezone, j.Keep, j.DestSubdir = a.ID, true, "America/Sao_Paulo", 1, "x"
		id, err := st.CreateJob(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	pai := mk(&store.Job{Name: "tokio", Kind: "group", Cron: "0 21 * * *"})
	var etapas []int64
	for i, n := range []string{"Arquivos", "mysql-prod", "mysql-dev"} {
		etapas = append(etapas, mk(&store.Job{Name: "tokio - " + n, Kind: "files", Paths: []string{"/etc"}, ParentID: &pai, StepLabel: n, StepPos: i + 1}))
	}
	simples := mk(&store.Job{Name: "outro", Kind: "files", Paths: []string{"/srv"}, Cron: "0 1 * * *"})
	t0, t1 := time.Now().UTC().Add(-time.Hour), time.Now().UTC()
	apply := func(r store.Report) {
		t.Helper()
		r.AgentID, r.Final, r.Status, r.StartedAt, r.FinishedAt = a.ID, true, "ok", t0, t1
		if _, _, err := st.ApplyReportX(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	apply(store.Report{UID: "pai", JobID: pai})
	apply(store.Report{UID: "e1", JobID: etapas[0], GroupUID: "pai", CloudStatus: "ok", CloudVerifiedBy: "sha256"})
	apply(store.Report{UID: "e2", JobID: etapas[1], GroupUID: "pai", CloudStatus: "ok", CloudVerifiedBy: "sha256"})
	apply(store.Report{UID: "e3", JobID: etapas[2], GroupUID: "pai", CloudStatus: "failed"})
	apply(store.Report{UID: "s1", JobID: simples})
	st.DB.Exec("UPDATE runs SET dest_name='nas-cpd › /volume1/backup-tokio' WHERE uid IN ('e1','e2','e3')")

	runs, err := st.ListRunsOf(ctx, a.ID, 0, "", time.Time{}, time.Time{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FillStepsStorage(ctx, runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("o Histórico deve ter só o principal e o job simples: %d", len(runs))
	}
	for _, r := range runs {
		switch r.UID {
		case "pai":
			x := r.StepsStorage
			if x == nil || x.Steps != 3 || x.WithStorage != 3 || x.OK != 2 || x.Failed != 1 || len(x.Dests) != 1 || x.Dests[0] != "nas-cpd › /volume1/backup-tokio" {
				t.Fatalf("storage das etapas: %+v", x)
			}
		case "s1":
			if r.StepsStorage != nil {
				t.Fatalf("job simples não tem etapas: %+v", r.StepsStorage)
			}
		}
	}
}
