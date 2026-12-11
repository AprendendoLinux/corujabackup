package agentsrv

import (
	"context"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Servidor pausado (0.0.70): a agenda vai ao agente com os jobs desligados, nada é dado como perdido enquanto ele está
// pausado, e ao retomar os horários do tempo da pausa não são cobrados; o seguinte, sim.
func TestServidorPausadoSemAgendaNemPerdidos(t *testing.T) {
	r := newRig(t)
	cli := pb.NewAgentServiceClient(dial(t, r.addr, r.fp))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	en, _ := cli.Enroll(ctx, &pb.EnrollRequest{Token: r.newToken(t, "srv-pausa")})
	jid, err := r.st.CreateJob(ctx, &store.Job{Name: "p", AgentID: en.AgentId, Kind: "files", Enabled: true, Cron: "*/30 * * * *", Timezone: "UTC", Paths: []string{"/etc"}, DestSubdir: "p", Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	r.st.DB.Exec("UPDATE jobs SET updated_at = ? WHERE id = ?", time.Now().UTC().Add(-72*time.Hour), jid)
	now := time.Now().UTC()
	if err := r.st.PauseAgent(ctx, en.AgentId, "admin", now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// agenda: o job vai, mas desligado
	st, _ := cli.Connect(authCtx(ctx, en.AgentId, en.Credential))
	st.Send(&pb.AgentMessage{Body: &pb.AgentMessage_Hello{Hello: &pb.Hello{AgentVersion: "0.0.70"}}})
	var sync *pb.SyncJobs
	for sync == nil {
		m, err := st.Recv()
		if err != nil {
			t.Fatal(err)
		}
		sync = m.GetSyncJobs()
	}
	if len(sync.Jobs) != 1 || sync.Jobs[0].Enabled {
		t.Fatalf("pausado: o job deveria ir sem agenda: %+v", sync.Jobs)
	}

	r.srv.CheckMissed(ctx, now)
	if runs, _ := r.st.ListRuns(ctx, jid, "missed", 10); len(runs) != 0 {
		t.Fatalf("pausado não gera perdidos: %d", len(runs))
	}

	// retoma agora: a agenda volta e os horários da pausa não são cobrados
	if err := r.st.ResumeAgent(ctx, en.AgentId, now); err != nil {
		t.Fatal(err)
	}
	r.srv.PushJobs(ctx, en.AgentId)
	for sync = nil; sync == nil; {
		m, err := st.Recv()
		if err != nil {
			t.Fatal(err)
		}
		sync = m.GetSyncJobs()
	}
	if !sync.Jobs[0].Enabled {
		t.Fatalf("retomado: o job volta à agenda: %+v", sync.Jobs)
	}
	r.srv.CheckMissed(ctx, now)
	if runs, _ := r.st.ListRuns(ctx, jid, "missed", 10); len(runs) != 0 {
		t.Fatalf("os horários do tempo da pausa não são cobrados: %d", len(runs))
	}
	// um horário depois de retomar, sem o agente rodar: esse é perdido
	r.srv.CheckMissed(ctx, now.Add(time.Hour))
	if runs, _ := r.st.ListRuns(ctx, jid, "missed", 10); len(runs) != 1 || runs[0].ScheduledFor.Before(now) {
		t.Fatalf("depois de retomar, o horário não cumprido é perdido: %+v", runs)
	}
	a, _ := r.st.AgentByID(ctx, en.AgentId)
	if a.Paused() || a.ResumedAt == nil || !a.AlertsOffline() {
		t.Fatalf("estado depois de retomar: %+v", a)
	}
}
