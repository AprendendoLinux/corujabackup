package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/testutil"
)

// O caso do tokio em 09/12/2026: o canal caiu durante a etapa de arquivos, o agente reconectou em 2 s listando só o job
// principal, o Server deu a etapa como perdida e depois descartou o resultado real (191 GiB, conferido).
func TestEtapaNaoSePerdeNaReconexaoEFalhaDeEtapaEhFalhaDoJob(t *testing.T) {
	st := store.New(testutil.DB(t))
	ctx := context.Background()
	h := auth.SHA256Hex("tok-etapas")
	st.CreateEnrollToken(ctx, h, "tokio", 0, time.Now().UTC().Add(time.Hour))
	a, err := st.Enroll(ctx, h, "tokio", "linux", "amd64", "0.0.61", "10.0.0.9", auth.SHA256Hex("c"))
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
	arq := mk(&store.Job{Name: "tokio - Arquivos", Kind: "files", Paths: []string{"/etc"}, ParentID: &pai, StepLabel: "Arquivos", StepPos: 1})
	ban := mk(&store.Job{Name: "tokio - mysql", Kind: "files", Paths: []string{"/srv"}, ParentID: &pai, StepLabel: "mysql-prod-9.0", StepPos: 2})
	t0 := time.Now().UTC().Add(-40 * time.Minute)
	apply := func(r store.Report) {
		t.Helper()
		r.AgentID = a.ID
		if _, _, err := st.ApplyReportX(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	get := func(uid string) *store.Run {
		t.Helper()
		r, err := st.RunByUID(ctx, uid)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	apply(store.Report{UID: "pai-1", JobID: pai, Trigger: "schedule", Started: true, StartedAt: t0})
	apply(store.Report{UID: "arq-1", JobID: arq, Trigger: "schedule", Started: true, StartedAt: t0, GroupUID: "pai-1"})
	st.DB.Exec("UPDATE runs SET created_at=? WHERE uid IN ('pai-1','arq-1')", t0)

	// 1) reconexão de um agente 0.0.61 (lista só o principal): a etapa segue viva
	if n, err := st.FailStaleRuns(ctx, a.ID, []string{"pai-1"}); err != nil || n != 0 {
		t.Fatalf("etapa dada como perdida: %d %v", n, err)
	}
	if r := get("arq-1"); r.Status != "running" {
		t.Fatalf("etapa: %+v", r)
	}

	// 2) o agente realmente perdeu tudo: as duas caem, com o motivo de execução perdida
	if n, err := st.FailStaleRuns(ctx, a.ID, nil); err != nil || n != 2 {
		t.Fatalf("perdidas: %d %v", n, err)
	}
	// andamento atrasado não reabre a execução perdida
	apply(store.Report{UID: "arq-1", JobID: arq, Phase: "compress", ProgressPct: 50, GroupUID: "pai-1"})
	if r := get("arq-1"); r.Status != "failed" || r.Error != store.LostRunError {
		t.Fatalf("andamento reabriu: %+v", r)
	}

	// 3) ... mas o resultado real chega depois: ele vale
	apply(store.Report{UID: "arq-1", JobID: arq, Final: true, Status: "ok", StartedAt: t0, FinishedAt: time.Now().UTC(), BytesOutput: 191 << 30, Files: 470864,
		SHA256: "abc", OutputName: "tokio_tokio-arquivos.tar.gz", GroupUID: "pai-1", Logs: []store.RunLog{{Seq: 9, At: time.Now(), Level: "info", Text: "concluído com sucesso"}}})
	if r := get("arq-1"); r.Status != "ok" || r.Error != "" || r.OutputName != "tokio_tokio-arquivos.tar.gz" || r.Files != 470864 {
		t.Fatalf("resultado real descartado: %+v", r)
	}
	// e um resultado repetido não muda mais nada
	apply(store.Report{UID: "arq-1", JobID: arq, Final: true, Status: "failed", Error: "outro", GroupUID: "pai-1"})
	if r := get("arq-1"); r.Status != "ok" {
		t.Fatalf("resultado repetido alterou: %+v", r)
	}

	// 4) etapa com falha => o job principal termina COM FALHA, mesmo que o agente mande "aviso"
	apply(store.Report{UID: "pai-2", JobID: pai, Trigger: "schedule", Started: true, StartedAt: t0})
	apply(store.Report{UID: "arq-2", JobID: arq, Final: true, Status: "failed", Error: store.LostRunError, StartedAt: t0, FinishedAt: t0, GroupUID: "pai-2"})
	apply(store.Report{UID: "ban-2", JobID: ban, Final: true, Status: "warning", StartedAt: t0, FinishedAt: t0, GroupUID: "pai-2"})
	apply(store.Report{UID: "pai-2", JobID: pai, Final: true, Status: "warning", StartedAt: t0, FinishedAt: time.Now().UTC()})
	if r := get("pai-2"); r.Status != "failed" || !strings.Contains(r.Error, "1 etapa(s) com falha — Arquivos: o agente foi reiniciado") {
		t.Fatalf("principal: %+v", r)
	}
	// sem etapa com falha, o aviso continua aviso
	apply(store.Report{UID: "pai-3", JobID: pai, Trigger: "schedule", Started: true, StartedAt: t0})
	apply(store.Report{UID: "ban-3", JobID: ban, Final: true, Status: "warning", StartedAt: t0, FinishedAt: t0, GroupUID: "pai-3"})
	apply(store.Report{UID: "pai-3", JobID: pai, Final: true, Status: "warning", StartedAt: t0, FinishedAt: time.Now().UTC()})
	if r := get("pai-3"); r.Status != "warning" {
		t.Fatalf("aviso virou: %+v", r)
	}
}
