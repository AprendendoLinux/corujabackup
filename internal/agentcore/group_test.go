package agentcore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// Job com várias etapas: o principal dispara pela agenda, as etapas rodam em sequência (mesmo sem agenda própria), cada
// uma com o próprio relatório ligado ao do principal; o principal fica com o pior estado, a soma dos bytes e o resumo.
func TestJobComEtapas(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.core.Run(ctx)
	group := &pb.JobSpec{JobId: 10, Name: "servidor", Kind: KindGroup, Enabled: true, Cron: "10 3 * * *", Timezone: "UTC", Version: 1, Steps: []int64{11, 12, 13}}
	s1, s2, s3 := spec(11, "servidor - arquivos", "10 3 * * *"), spec(12, "falha", "10 3 * * *"), spec(13, "aviso", "10 3 * * *")
	s1.StepLabel, s2.StepLabel, s3.StepLabel = "arquivos", "banco", "roteador"
	for _, s := range []*pb.JobSpec{s1, s2, s3} {
		s.Enabled = false // etapas não têm agenda própria
	}
	r.core.SyncJobs([]*pb.JobSpec{group, s1, s2, s3})
	r.advance(10 * time.Minute) // 03:10: só o principal dispara
	r.core.Tick()
	f := r.finished(t, 4)
	r.mu.Lock()
	runs := append([]string(nil), r.runs...)
	r.mu.Unlock()
	if strings.Join(runs, ",") != "servidor - arquivos,falha,aviso" {
		t.Fatalf("etapas em sequência: %v", runs)
	}
	var g *pb.RunReport
	steps := map[int64]*pb.RunReport{}
	for _, x := range f {
		if x.JobId == 10 {
			g = x
		} else {
			steps[x.JobId] = x
		}
	}
	if g == nil || g.GroupUid != "" || g.Trigger != "schedule" || g.ScheduledForMs == 0 {
		t.Fatalf("relatório do principal: %+v", g)
	}
	for id, x := range steps {
		if x.GroupUid != g.RunUid || x.RunUid == g.RunUid || x.ScheduledForMs != g.ScheduledForMs {
			t.Fatalf("etapa %d não está ligada ao principal: %+v", id, x)
		}
	}
	if steps[11].Status != "ok" || steps[12].Status != "failed" || steps[13].Status != "warning" {
		t.Fatalf("estados das etapas: %s %s %s", steps[11].Status, steps[12].Status, steps[13].Status)
	}
	// o principal: pior estado (falhou), a etapa que falhou nomeada, os bytes somados e o resumo no log
	if g.Status != "failed" || !strings.Contains(g.Error, "banco") || g.BytesOutput != 10 || g.Files != 3 || g.OutputName != "" {
		t.Fatalf("principal: %+v", g)
	}
	var log strings.Builder
	for _, l := range g.Logs {
		log.WriteString(l.Text + "\n")
	}
	for _, want := range []string{"3 etapa(s)", "etapa 1 de 3: arquivos", "banco: falhou", "roteador: concluída com avisos"} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("faltou %q no log:\n%s", want, log.String())
		}
	}
	// as etapas sozinhas não disparam pela agenda
	r.mu.Lock()
	r.sent, r.runs = nil, nil
	r.mu.Unlock()
	r.core.Tick()
	time.Sleep(200 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.runs) != 0 {
		t.Fatalf("etapas rodaram sozinhas: %v", r.runs)
	}
}

// Cancelar a execução do principal interrompe a etapa em andamento e pula as seguintes.
func TestJobComEtapasCancelado(t *testing.T) {
	r := newRig(t)
	r.exec = make(chan struct{}) // cada etapa fica esperando
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.core.Run(ctx)
	group := &pb.JobSpec{JobId: 20, Name: "g", Kind: KindGroup, Enabled: true, Cron: "0 0 1 1 *", Timezone: "UTC", Steps: []int64{21, 22}}
	a, b := spec(21, "a", "0 0 1 1 *"), spec(22, "b", "0 0 1 1 *")
	a.Enabled, b.Enabled = false, false
	r.core.SyncJobs([]*pb.JobSpec{group, a, b})
	r.core.Enqueue(20, "g1", "manual", time.Time{})
	time.Sleep(200 * time.Millisecond)
	r.core.Cancel("g1", false)
	f := r.finished(t, 2)
	var g *pb.RunReport
	for _, x := range f {
		if x.RunUid == "g1" {
			g = x
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if g == nil || g.Status != "canceled" || len(r.runs) != 1 {
		t.Fatalf("cancelado: %+v, etapas que rodaram: %v", g, r.runs)
	}
}

// Numa reconexão, o Hello lista as execuções ativas: com uma etapa rodando, ela precisa estar lá junto com o principal
// (sem isso, o Server dava a etapa como perdida — tokio, 09/12/2026). Terminada, sai da lista.
func TestEtapaEmAndamentoEstaNasAtivas(t *testing.T) {
	r := newRig(t)
	r.exec = make(chan struct{}) // a etapa fica esperando
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.core.Run(ctx)
	group := &pb.JobSpec{JobId: 30, Name: "g", Kind: KindGroup, Enabled: true, Cron: "0 0 1 1 *", Timezone: "UTC", Steps: []int64{31}}
	a := spec(31, "a", "0 0 1 1 *")
	a.Enabled = false
	r.core.SyncJobs([]*pb.JobSpec{group, a})
	r.core.Enqueue(30, "g1", "manual", time.Time{})
	var act []string
	for i := 0; i < 50; i++ {
		if act = r.core.ActiveRuns(); len(act) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(act) != 2 || (act[0] != "g1" && act[1] != "g1") {
		t.Fatalf("ativas durante a etapa: %v", act)
	}
	close(r.exec)
	r.finished(t, 2)
	for i := 0; i < 50 && len(r.core.ActiveRuns()) > 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if act := r.core.ActiveRuns(); len(act) != 0 {
		t.Fatalf("ficou na lista: %v", act)
	}
}
