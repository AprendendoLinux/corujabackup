package agentcore

// Jobs com várias etapas (0.0.34): o job principal (kind "group") só tem agenda e a lista das etapas; cada etapa é um job
// próprio (arquivos, banco de dados ou MikroTik), com o próprio arquivo de backup, cadeia, catálogo e restauração. Quando
// o principal dispara, as etapas rodam em sequência, cada uma com a sua execução (ligada à do principal por group_uid), e
// o principal recebe um relatório com o resultado de cada uma.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// KindGroup é o tipo do job principal de um job com várias etapas.
const KindGroup = "group"

// pior estado entre as etapas (o do principal)
var statusRank = map[string]int{"ok": 0, "warning": 1, "canceled": 2, "failed": 3}

// executeGroup roda as etapas de um job com várias etapas, uma depois da outra, e entrega o relatório do principal.
func (c *Core) executeGroup(parent context.Context, r runReq) {
	ctx, cancel := context.WithCancel(parent)
	started := c.now()
	var lmu sync.Mutex
	var logs []*pb.LogLine
	logf := func(level, f string, a ...any) {
		lmu.Lock()
		defer lmu.Unlock()
		txt := fmt.Sprintf(f, a...)
		logs = append(logs, &pb.LogLine{Seq: int32(len(logs) + 1), UnixMs: ms(c.now()), Level: level, Text: txt})
		c.log.Info(txt, "job", r.spec.Name, "nível", level)
	}
	var curMu sync.Mutex
	cur := "" // etapa em andamento
	c.mu.Lock()
	var once sync.Once
	// cancelar o principal interrompe a etapa em andamento (com a escolha de manter ou apagar o que ela já copiou) e pula
	// as seguintes; as etapas que já terminaram são backups completos e ficam
	stop := func(keep bool) {
		once.Do(func() {
			logf("warn", "cancelamento pedido: interrompendo as etapas (as que já terminaram ficam; na etapa em andamento, o que já foi copiado será %s)…",
				map[bool]string{true: "mantido", false: "apagado"}[keep])
		})
		cancel()
		curMu.Lock()
		uid := cur
		curMu.Unlock()
		if uid != "" {
			c.Cancel(uid, keep)
		}
	}
	c.running[r.uid] = stop
	steps := make([]*pb.JobSpec, 0, len(r.spec.Steps))
	for _, id := range r.spec.Steps {
		steps = append(steps, c.jobs[id])
	}
	c.mu.Unlock()
	if keep, ok := c.takePreCancel(r.uid); ok { // pedido enquanto esperava na fila
		stop(keep)
	}
	defer func() {
		cancel()
		c.mu.Lock()
		delete(c.running, r.uid)
		delete(c.busyJobs, r.spec.JobId)
		delete(c.active, r.uid)
		c.mu.Unlock()
	}()

	base := &pb.RunReport{RunUid: r.uid, JobId: r.spec.JobId, Trigger: r.trigger, ScheduledForMs: ms(r.scheduledFor), StartedMs: ms(started), JobVersion: r.spec.Version}
	start := proto.Clone(base).(*pb.RunReport)
	start.State = pb.RunReport_STARTED
	c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: start}})
	logf("info", "iniciando o job %q (%s): %d etapa(s)", r.spec.Name, r.trigger, len(steps))

	fin := proto.Clone(base).(*pb.RunReport)
	fin.State, fin.BackupKind, fin.Status = pb.RunReport_FINISHED, ModeFull, "ok"
	var failed []string
	worst := func(st string) {
		if statusRank[st] > statusRank[fin.Status] {
			fin.Status = st
		}
	}
	if len(steps) == 0 {
		worst("failed")
		failed = append(failed, "o job não tem etapas (aguarde a sincronização com o Server)")
	}
	for i, sp := range steps {
		if ctx.Err() != nil {
			logf("warn", "etapa %d de %d pulada: backup cancelado", i+1, len(steps))
			worst("canceled")
			continue
		}
		if sp == nil {
			logf("error", "etapa %d de %d: desconhecida neste agente (aguarde a sincronização com o Server)", i+1, len(steps))
			worst("failed")
			failed = append(failed, fmt.Sprintf("etapa %d", i+1))
			continue
		}
		label := sp.StepLabel
		if label == "" {
			label = sp.Name
		}
		logf("info", "etapa %d de %d: %s", i+1, len(steps), label)
		mode := RunByRule
		if sp.Kind == "files" || sp.Kind == "" {
			mode = r.mode // full/incremental pedido à mão vale para as etapas de arquivos
		}
		uid := auth.NewUUID()
		c.mu.Lock()
		c.active[uid] = true // um cancelamento que chegue antes de a etapa começar não se perde (vira preCancel)
		c.mu.Unlock()
		curMu.Lock()
		cur = uid
		curMu.Unlock()
		// a etapa roda com o contexto do agente (encerrar o agente ≠ cancelar); o cancelamento do principal chega por c.Cancel
		// o andamento da etapa também aparece no principal ("etapa 3 de 6: mysql-prod-master · banco X (3 de 29)")
		stepNo, stepLabel := i+1, label
		onProgress := func(st ProgressState) {
			st.Step, st.Steps = stepNo, len(steps)
			if st.Detail != "" {
				st.Detail = stepLabel + " · " + st.Detail
			} else {
				st.Detail = stepLabel
			}
			c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: progressReport(base, st)}})
		}
		rep := c.execute(parent, runReq{spec: sp, uid: uid, trigger: r.trigger, scheduledFor: r.scheduledFor, mode: mode, groupUID: r.uid, onProgress: onProgress})
		curMu.Lock()
		cur = ""
		curMu.Unlock()

		if rep == nil { // o agente está encerrando
			return
		}
		worst(rep.Status)
		fin.BytesSource += rep.BytesSource
		fin.BytesOutput += rep.BytesOutput
		fin.Files += rep.Files
		if rep.BackupKind == ModeIncremental {
			fin.BackupKind = ModeIncremental
		}
		switch rep.Status {
		case "ok":
			logf("info", "  %s: concluída (%s)", label, HumanBytes(rep.BytesOutput))
		case "warning":
			logf("warn", "  %s: concluída com avisos:", label)
			stepIssues(rep, logf)
		case "canceled":
			logf("warn", "  %s: cancelada", label)
		default:
			logf("error", "  %s: falhou: %s", label, rep.Error)
			stepIssues(rep, logf)
			failed = append(failed, label+": "+rep.Error)
		}
	}
	fin.FinishedMs = ms(c.now())
	switch {
	case parent.Err() != nil:
		return // o agente está encerrando
	case ctx.Err() != nil:
		fin.Status, fin.Error = "canceled", "cancelado pelo usuário"
	case len(failed) > 0:
		// o motivo de cada etapa vai junto (0.0.60): quem lê o aviso já sabe o que aconteceu, sem abrir a etapa
		fin.Error = fmt.Sprintf("%d etapa(s) com falha — %s", len(failed), strings.Join(failed, " ‖ "))
	}
	level := map[string]string{"ok": "info", "warning": "warn", "canceled": "warn"}[fin.Status]
	if level == "" {
		level = "error"
	}
	logf(level, "%s", groupSummary(fin.Status, len(steps), c.now().Sub(started)))
	lmu.Lock()
	fin.Logs = logs
	lmu.Unlock()
	c.deliver(fin)
}

func groupSummary(status string, n int, d time.Duration) string {
	switch status {
	case "ok":
		return fmt.Sprintf("concluído com sucesso: %d etapa(s) em %s", n, d.Round(time.Second))
	case "warning":
		return "concluído com avisos em alguma etapa"
	case "canceled":
		return "backup cancelado"
	}
	return "falhou em alguma etapa (as outras foram salvas normalmente)"
}

// stepIssues repete no log do principal os avisos e erros de uma etapa (até 12), para o resumo dizer o que houve.
func stepIssues(rep *pb.RunReport, logf func(level, f string, a ...any)) {
	n := 0
	for _, l := range rep.Logs {
		if l.Level != "warn" && l.Level != "error" {
			continue
		}
		if strings.HasPrefix(l.Text, "concluído com") || strings.HasPrefix(l.Text, "falhou:") {
			continue // o resumo da própria etapa: já está na linha acima
		}
		if n++; n > 12 {
			logf("warn", "      … (mais avisos no log da etapa)")
			return
		}
		logf(l.Level, "      %s", l.Text)
	}
}
