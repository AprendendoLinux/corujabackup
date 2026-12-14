package agentcore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// 0.0.77: o horário que chega com a execução anterior do job ainda rodando é relatado como "skipped" (não "failed").
func TestHorarioComAAnteriorRodandoEPulado(t *testing.T) {
	r := newRig(t)
	r.exec = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.core.Run(ctx)
	r.core.SyncJobs([]*pb.JobSpec{spec(1, "longo", "*/10 * * * *")})
	r.advance(10 * time.Minute)
	r.core.Tick() // começa e fica rodando
	time.Sleep(200 * time.Millisecond)
	r.advance(10 * time.Minute)
	r.core.Tick() // o seguinte chega com o anterior rodando
	f := r.finished(t, 1)
	if f[0].Status != StatusSkipped || f[0].Error == "" {
		t.Fatalf("o horário seguinte deveria ser pulado: %+v", f[0])
	}
	close(r.exec)
	if f := r.finished(t, 2); f[1].Status != "ok" {
		t.Fatalf("o anterior termina normalmente: %+v", f[1])
	}
}

// 0.0.77: o andamento leva o tipo e o nome desde o início, e uma falha mantém o que foi feito (bytes e itens), sem apontar
// um arquivo que não chegou a existir.
func TestFalhaMantemOAndamento(t *testing.T) {
	r := newRig(t)
	r.core.exec = func(ctx context.Context, job FilesJob, loc *time.Location, now time.Time, h Hooks) (Result, error) {
		h.Progress(Result{BytesSource: 100, BytesOutput: 80, Files: 7, OutputName: "srv_job_2026.tar.gz"})
		return Result{}, errors.New("a rede caiu")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.core.Run(ctx)
	r.core.SyncJobs([]*pb.JobSpec{spec(1, "rede", "*/10 * * * *")})
	r.advance(10 * time.Minute)
	r.core.Tick()
	f := r.finished(t, 1)[0]
	if f.Status != "failed" || f.BytesSource != 100 || f.BytesOutput != 80 || f.Files != 7 || f.OutputName != "" || f.BackupKind != ModeFull {
		t.Fatalf("relatório da falha: %+v", f)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.sent {
		if x.State == pb.RunReport_PROGRESS && x.Files == 7 {
			if x.OutputName != "srv_job_2026.tar.gz" || x.BackupKind != ModeFull {
				t.Fatalf("andamento sem o nome ou o tipo: %+v", x)
			}
			return
		}
	}
	t.Fatal("o andamento não foi enviado")
}
