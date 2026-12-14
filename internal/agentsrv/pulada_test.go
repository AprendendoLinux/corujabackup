package agentsrv

import (
	"context"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"google.golang.org/protobuf/proto"
)

// Execução pulada (0.0.77): o horário em que a anterior ainda rodava fica como "skipped", e não "failed", tanto no relato
// novo quanto no de um agente antigo ("failed" com o motivo "pulado: …"). E o andamento leva o tipo e o nome desde o
// início, com os valores mantidos por uma falha.
func TestExecucaoPuladaEAndamentoAoVivo(t *testing.T) {
	r := newRig(t)
	cli := pb.NewAgentServiceClient(dial(t, r.addr, r.fp))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	en, _ := cli.Enroll(ctx, &pb.EnrollRequest{Token: r.newToken(t, "srv-pulada")})
	jid, err := r.st.CreateJob(ctx, &store.Job{Name: "p", AgentID: en.AgentId, Kind: "files", Enabled: true, Cron: "0 0 * * *", Timezone: "UTC", Paths: []string{"/etc"}, DestSubdir: "p", Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, rep := range []*pb.RunReport{
		{RunUid: "novo-pulado", Status: "skipped", Error: "pulado: a execução anterior deste job ainda não terminou"},
		{RunUid: "antigo-pulado", Status: "failed", Error: "pulado: a execução anterior deste job ainda não terminou"},
	} {
		rep.JobId, rep.State, rep.Trigger = jid, pb.RunReport_FINISHED, "schedule"
		rep.ScheduledForMs = now.Add(time.Duration(i) * time.Minute).UnixMilli()
		rep.StartedMs, rep.FinishedMs = now.UnixMilli(), now.UnixMilli()
		if err := r.st.ApplyReport(ctx, reportFrom(en.AgentId, rep)); err != nil {
			t.Fatal(err)
		}
		run, err := r.st.RunByUID(ctx, rep.RunUid)
		if err != nil || run.Status != "skipped" {
			t.Fatalf("%s: esperava skipped: %+v %v", rep.RunUid, run, err)
		}
	}

	// andamento: tipo, nome, bytes e itens aparecem enquanto roda; a falha mantém o que foi feito e limpa o nome
	base := &pb.RunReport{RunUid: "ao-vivo", JobId: jid, Trigger: "manual", StartedMs: now.UnixMilli()}
	st := proto.Clone(base).(*pb.RunReport)
	st.State = pb.RunReport_STARTED
	r.st.ApplyReport(ctx, reportFrom(en.AgentId, st))
	pr := proto.Clone(base).(*pb.RunReport)
	pr.State, pr.Phase, pr.BackupKind, pr.OutputName = pb.RunReport_PROGRESS, "copying_files", "incremental", "srv_p_2026-12-14_00h-01m-00s"
	pr.BytesSource, pr.BytesOutput, pr.Files = 5<<20, 4<<20, 42
	if err := r.st.ApplyReport(ctx, reportFrom(en.AgentId, pr)); err != nil {
		t.Fatal(err)
	}
	run, _ := r.st.RunByUID(ctx, "ao-vivo")
	if run.BackupKind != "incremental" || run.OutputName != pr.OutputName || run.BytesSource != 5<<20 || run.BytesOutput != 4<<20 || run.Files != 42 {
		t.Fatalf("andamento ao vivo: %+v", run)
	}
	fin := proto.Clone(base).(*pb.RunReport)
	fin.State, fin.Status, fin.Error, fin.FinishedMs = pb.RunReport_FINISHED, "failed", "a rede caiu", now.Add(time.Minute).UnixMilli()
	fin.BackupKind, fin.BytesSource, fin.BytesOutput, fin.Files = "incremental", 5<<20, 4<<20, 42
	if err := r.st.ApplyReport(ctx, reportFrom(en.AgentId, fin)); err != nil {
		t.Fatal(err)
	}
	run, _ = r.st.RunByUID(ctx, "ao-vivo")
	if run.Status != "failed" || run.BackupKind != "incremental" || run.BytesOutput != 4<<20 || run.Files != 42 || run.OutputName != "" {
		t.Fatalf("a falha mantém tipo, bytes e itens e não aponta um arquivo que não existe: %+v", run)
	}
}
