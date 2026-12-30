package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/dockerapi"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/sched"
	"github.com/AprendendoLinux/corujabackup/internal/uploader"
)

const (
	CatchUpWindow = 6 * time.Hour // se o agente estava parado, ainda roda um backup atrasado até esse limite
	tickEvery     = 15 * time.Second
	maxLogLines   = 2000
)

type Config struct {
	HostRoot  string // raiz do servidor vista pelo agente ("/" fora de contêiner; "/host" com o host montado)
	BackupDir string // pasta de backups padrão do agente (jobs sem uma pasta escolhida na interface)
	// HostWriteRoot é a raiz gravável do servidor (montagem separada da origem), usada somente para gravar na pasta de backup
	// local escolhida na interface. Vazio ou inexistente = o agente só grava em BackupDir.
	HostWriteRoot string
	// BackupRoots limita as pastas do servidor que podem receber backups. Vazio = qualquer uma (menos as do sistema).
	BackupRoots []string
	// Defesa em profundidade: o agente só executa o que a política local permitir, mesmo que o Server (ou quem o controla)
	// peça outra coisa. Vazio = sem restrição.
	AllowedPaths      []string // pastas que podem ser salvas (e tudo dentro delas)
	AllowedContainers []string // contêineres de banco em que o dump pode rodar (padrões com * e ?)
	// DestDir é a única raiz onde destinos "pasta local" podem gravar (volumes montados: NFS, iSCSI, disco externo).
	DestDir string
}

// Executor roda um job. Trocável nos testes.
type Executor func(ctx context.Context, job FilesJob, loc *time.Location, now time.Time, h Hooks) (Result, error)

type runReq struct {
	spec         *pb.JobSpec
	uid          string
	trigger      string
	scheduledFor time.Time
	mode         string // execução manual: RunByRule, RunFull ou RunInc
	groupUID     string // etapa de um job com várias etapas: uid da execução do principal
	// onProgress, numa etapa, repassa o andamento à execução do principal (que mostra "etapa 3 de 6 · …")
	onProgress func(ProgressState)
}

// Core é o "cérebro" do agente: agenda, executa um backup por vez e relata ao Server (quando conectado).
type Core struct {
	cfg   Config
	st    *State
	dl    downloader
	cf    fetcher
	log   *slog.Logger
	now   func() time.Time
	exec  Executor
	queue chan runReq

	mu        sync.Mutex
	jobs      map[int64]*pb.JobSpec
	lastFire  map[int64]int64
	running   map[string]func(keep bool)  // por run_uid; keep: o usuário pediu para manter o que já foi copiado (0.0.98)
	preCancel map[string]bool             // cancelamento pedido enquanto a execução esperava na fila (valor: keep)
	busyJobs  map[int64]bool              // jobs enfileirados ou rodando
	lastSweep time.Time                   // última faxina dos jobs excluídos
	active    map[string]bool             // run_uid enfileirados ou rodando (vai no Hello)
	lastProg  map[string]Result           // último andamento de cada execução (preenche o relatório de uma falha)
	actions   map[string]bool             // ações posteriores em andamento (tipo:run_uid)
	send      func(*pb.AgentMessage) bool // nil quando desconectado
	linkSince time.Time                   // quando a conexão com o Server mudou pela última vez (ícone da bandeja)

	docker  *dockerapi.Client
	upload  UploadFn
	waiters map[string]chan *pb.ServerMessage
	httpc   *httpClientHolder
}

type httpClientHolder struct{ opt uploader.Options }

// CloudInfo é o resultado do envio à nuvem já verificado pelo Server.
type CloudInfo struct {
	Path       string
	Hash       string
	VerifiedBy string
	Retention  []string
	SpaceWarn  string // 0.0.100: o Server avisa que o espaço que sobrou na nuvem não comporta mais um ou dois backups
}

// UploadFn envia o arquivo à nuvem (trocável nos testes). progress recebe 0..100.
type UploadFn func(ctx context.Context, spec *pb.JobSpec, runUID string, res Result, h Hooks, progress func(pct int)) (CloudInfo, error)

func New(cfg Config, st *State, log *slog.Logger) *Core {
	c := &Core{cfg: cfg, st: st, log: log, now: time.Now, queue: make(chan runReq, 64),
		jobs: map[int64]*pb.JobSpec{}, lastFire: st.LoadLastFire(), running: map[string]func(bool){}, preCancel: map[string]bool{}, busyJobs: map[int64]bool{},
		active: map[string]bool{}, lastProg: map[string]Result{}, actions: map[string]bool{}, docker: dockerapi.New(os.Getenv("CORUJA_DOCKER_SOCKET")), waiters: map[string]chan *pb.ServerMessage{}, httpc: &httpClientHolder{}}
	c.upload = c.uploadToCloud
	for _, j := range st.LoadJobs() {
		c.jobs[j.JobId] = j
	}
	c.exec = func(ctx context.Context, job FilesJob, loc *time.Location, now time.Time, h Hooks) (Result, error) {
		var chosen string // caminho real da pasta escolhida na interface ("" = pasta de backups padrão)
		// no modo direto, um job de arquivos não usa pasta local; o de banco ainda precisa dela para o dump temporário
		if strings.HasPrefix(job.Subdir, "/") && (job.out == nil || job.DB != nil || job.Mikrotik != nil) {
			var err error
			if chosen, err = c.localDir(job.Subdir); err != nil {
				return Result{}, err
			}
			h.log("info", "pasta do backup local: %s", ShowPath(job.Subdir))
		}
		if job.Mikrotik != nil {
			if chosen != "" {
				return runMikrotik(ctx, job.prefix(), job.Mikrotik, ".", chosen, loc, now, h, job.out)
			}
			return runMikrotik(ctx, job.prefix(), job.Mikrotik, job.Subdir, c.cfg.BackupDir, loc, now, h, job.out)
		}
		if job.DB != nil {
			if chosen != "" {
				return runDatabase(ctx, job.prefix(), job.DB, ".", c.docker, chosen, loc, now, h, job.out)
			}
			return runDatabase(ctx, job.prefix(), job.DB, job.Subdir, c.docker, c.cfg.BackupDir, loc, now, h, job.out)
		}
		job.DestPath, job.Artifacts, job.OwnDirs = chosen, c.artifactDirs(), c.ownDirs()
		base, release := c.sourceBase(ctx, job.Paths, h) // Windows: cópia de sombra das unidades (VSS)
		defer release()
		return RunFiles(ctx, job, base, c.cfg.BackupDir, loc, now, h)
	}
	return c
}

// ownDirs são as pastas do agente que nunca entram num backup (além da pasta de backups).
func (c *Core) ownDirs() []string {
	// a pasta de backups padrão também: um job que grava noutra pasta não pode levar os backups dos outros (0.0.60)
	dirs := []string{c.cfg.DestDir, c.cfg.BackupDir}
	if c.st != nil {
		// dados do agente: a credencial e os jobs (com senhas de bancos e de destinos) não podem ir para um backup
		dirs = append(dirs, c.st.dir)
	}
	return dirs
}

// ownPaths diz onde ficam, na máquina (como o seletor de pastas mostra), as pastas do próprio agente (0.0.60).
func (c *Core) ownPaths() []string {
	if IsWindows { // fora de contêiner: os caminhos são os da máquina
		var out []string
		for _, d := range c.ownDirs() {
			if l := logicalOf(d); l != "" && d != "" {
				out = append(out, l)
			}
		}
		return out
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	mounts := parseMountinfo(f)
	f.Close()
	return ownHostPaths(mounts, c.cfg.HostRoot, c.ownDirs()...)
}

// SetSender liga/desliga o canal com o Server (nil = offline: os resultados vão para a fila local).
func (c *Core) SetSender(f func(*pb.AgentMessage) bool) {
	c.mu.Lock()
	if (f == nil) != (c.send == nil) || c.linkSince.IsZero() {
		c.linkSince = time.Now()
	}
	c.send = f
	c.mu.Unlock()
}

// Status é o retrato do agente para o ícone da bandeja do Windows (0.0.91): conexão com o Server e o que está rodando.
type Status struct {
	Connected bool      `json:"conectado"`
	Since     time.Time `json:"desde"`                  // desde quando está conectado (ou desconectado)
	Backups   []string  `json:"backups,omitempty"`      // jobs na fila ou rodando
	Actions   int       `json:"restauracoes,omitempty"` // restaurações, downloads e leituras de backup em andamento
}

// Status devolve o retrato atual.
func (c *Core) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{Connected: c.send != nil, Since: c.linkSince, Actions: len(c.actions)}
	for id := range c.busyJobs {
		if j := c.jobs[id]; j != nil {
			st.Backups = append(st.Backups, j.GetName())
		}
	}
	sort.Strings(st.Backups)
	return st
}

func (c *Core) trySend(m *pb.AgentMessage) bool {
	c.mu.Lock()
	f := c.send
	c.mu.Unlock()
	return f != nil && f(m)
}

// SyncJobs substitui o conjunto de jobs (snapshot enviado pelo Server).
func (c *Core) SyncJobs(specs []*pb.JobSpec) {
	c.mu.Lock()
	next := make(map[int64]*pb.JobSpec, len(specs))
	now := c.now().Unix()
	for _, s := range specs {
		next[s.JobId] = s
		if _, known := c.lastFire[s.JobId]; !known {
			c.lastFire[s.JobId] = now // job novo: não cobra horários anteriores a ele
		}
	}
	c.jobs = next
	for id := range c.lastFire {
		if _, ok := next[id]; !ok {
			delete(c.lastFire, id)
		}
	}
	lf := copyMap(c.lastFire)
	c.mu.Unlock()
	if err := c.st.SaveJobs(specs); err != nil {
		c.log.Warn("não foi possível gravar os jobs localmente", "erro", err.Error())
	}
	_ = c.st.SaveLastFire(lf)
	c.log.Info("jobs sincronizados", "quantidade", len(specs))
	known := make(map[int64]bool, len(next))
	for id := range next {
		known[id] = true
	}
	if err := c.st.MarkOrphans(known, c.now()); err != nil {
		c.log.Warn("não foi possível anotar os jobs excluídos", "erro", err.Error())
	}
	c.sweepOrphans()
}

// sweepOrphans apaga os catálogos e o retrato dos jobs excluídos há 7 dias (nunca os de um job em execução).
func (c *Core) sweepOrphans() {
	c.mu.Lock()
	c.lastSweep = c.now()
	c.mu.Unlock()
	gone, err := c.st.SweepOrphans(c.now(), func(id int64) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.busyJobs[id]
	})
	for _, id := range gone {
		c.log.Info("catálogos e retrato de um job excluído removidos", "job", id)
	}
	if err != nil {
		c.log.Warn("não foi possível remover os catálogos de um job excluído", "erro", err.Error())
	}
}

func copyMap(m map[int64]int64) map[int64]int64 {
	o := make(map[int64]int64, len(m))
	for k, v := range m {
		o[k] = v
	}
	return o
}

// Tick dispara os jobs cujo horário chegou (ou que ficaram para trás dentro da janela de recuperação).
func (c *Core) Tick() {
	// a faxina (que mexe no disco) vem antes de ler o relógio: o agendador decide com o horário de agora
	c.mu.Lock()
	sweep := c.now().Sub(c.lastSweep) >= time.Hour
	c.mu.Unlock()
	if sweep {
		c.sweepOrphans()
	}
	now := c.now()
	c.mu.Lock()
	var due []runReq
	changed := false
	for id, spec := range c.jobs {
		if !spec.Enabled || (spec.Kind != "files" && spec.Kind != "database" && spec.Kind != "mikrotik" && spec.Kind != KindGroup) {
			continue
		}
		sc, err := sched.Parse(spec.Cron, spec.Timezone)
		if err != nil {
			continue
		}
		last := time.Unix(c.lastFire[id], 0)
		prev := sc.Prev(last, now)
		if prev.IsZero() {
			continue
		}
		c.lastFire[id] = prev.Unix()
		changed = true
		if now.Sub(prev) > CatchUpWindow {
			c.log.Warn("horário muito antigo, não será recuperado", "job", spec.Name, "previsto", prev.Format(time.RFC3339))
			continue
		}
		due = append(due, runReq{spec: spec, uid: auth.NewUUID(), trigger: "schedule", scheduledFor: prev})
	}
	lf := copyMap(c.lastFire)
	c.mu.Unlock()
	if changed {
		_ = c.st.SaveLastFire(lf)
	}
	for _, r := range due {
		c.Enqueue(r.spec.JobId, r.uid, r.trigger, r.scheduledFor)
	}
}

// Enqueue coloca um job na fila (um backup por vez). Manuais usam o run_uid criado pelo Server.
func (c *Core) Enqueue(jobID int64, uid, trigger string, scheduledFor time.Time) {
	c.EnqueueRun(jobID, uid, trigger, scheduledFor, RunByRule)
}

// EnqueueRun é Enqueue escolhendo o tipo num job incremental (RunByRule, RunFull ou RunInc).
func (c *Core) EnqueueRun(jobID int64, uid, trigger string, scheduledFor time.Time, mode string) {
	c.mu.Lock()
	spec := c.jobs[jobID]
	if spec == nil {
		c.mu.Unlock()
		c.log.Warn("job desconhecido, ignorado", "job", jobID)
		return
	}
	if c.busyJobs[jobID] {
		c.mu.Unlock()
		c.finishSkipped(spec, uid, trigger, scheduledFor, "pulado: a execução anterior deste job ainda não terminou")
		return
	}
	c.busyJobs[jobID] = true
	c.active[uid] = true
	c.mu.Unlock()
	select {
	case c.queue <- runReq{spec: spec, uid: uid, trigger: trigger, scheduledFor: scheduledFor, mode: mode}:
	default:
		c.mu.Lock()
		delete(c.busyJobs, jobID)
		delete(c.active, uid)
		c.mu.Unlock()
		c.finishSkipped(spec, uid, trigger, scheduledFor, "pulado: fila de backups cheia")
	}
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// StatusSkipped é a execução que não rodou (a anterior do job ainda estava em andamento, ou a fila estava cheia). Até a
// 0.0.76 ela ia como "failed"; o Server converte o relato dos agentes antigos pelo motivo ("pulado: …").
const StatusSkipped = "skipped"

func (c *Core) finishSkipped(spec *pb.JobSpec, uid, trigger string, sf time.Time, why string) {
	n := c.now()
	rep := &pb.RunReport{RunUid: uid, JobId: spec.JobId, State: pb.RunReport_FINISHED, Trigger: trigger, ScheduledForMs: ms(sf),
		StartedMs: ms(n), FinishedMs: ms(n), Status: StatusSkipped, Error: why, JobVersion: spec.Version,
		Logs: []*pb.LogLine{{Seq: 1, UnixMs: ms(n), Level: "warn", Text: why}}}
	c.deliver(rep)
}

// deliver grava na fila local e tenta enviar; a remoção acontece quando o Server confirma (ReportAck).
func (c *Core) deliver(rep *pb.RunReport) {
	if err := c.st.SpoolAdd(rep); err != nil {
		c.log.Error("não foi possível gravar o resultado na fila local", "erro", err.Error())
	}
	c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: rep}})
}

func (c *Core) Ack(uid string) { c.st.SpoolRemove(uid) }

// Replay reenvia o que ficou na fila local (chamado ao conectar e periodicamente).
func (c *Core) Replay() {
	for _, r := range c.st.SpoolList() {
		if !c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: r}}) {
			return
		}
	}
}

// Cancel interrompe uma execução (ou ação) em andamento; keep: manter o que já foi copiado. Uma execução ainda na fila é
// marcada e para assim que começar (0.0.98: antes ela rodava inteira depois do pedido).
func (c *Core) Cancel(uid string, keep bool) {
	c.mu.Lock()
	f := c.running[uid]
	if f == nil && c.active[uid] {
		c.preCancel[uid] = keep
	}
	c.mu.Unlock()
	if f != nil {
		f(keep)
	}
}

// takePreCancel devolve (e esquece) o cancelamento pedido enquanto a execução estava na fila.
func (c *Core) takePreCancel(uid string) (keep, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keep, ok = c.preCancel[uid]
	delete(c.preCancel, uid)
	return
}

// Run consome a fila (um backup por vez) e agenda o Tick; bloqueia até ctx terminar.
func (c *Core) Run(ctx context.Context) {
	go func() {
		t := time.NewTicker(tickEvery)
		defer t.Stop()
		c.Tick()
		n := 0
		for {
			select {
			case <-t.C:
				c.Tick()
				if n++; n%4 == 0 { // ~1 min: tenta de novo o que não foi confirmado
					c.Replay()
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		select {
		case r := <-c.queue:
			if r.spec.Kind == KindGroup {
				c.executeGroup(ctx, r)
			} else {
				c.execute(ctx, r)
			}
		case <-ctx.Done():
			return
		}
	}
}

// execute roda um job (ou uma etapa) e entrega o relatório final; devolve esse relatório (nil se o agente está encerrando).
func (c *Core) execute(parent context.Context, r runReq) *pb.RunReport {
	// o cancelamento pedido no painel leva ErrUserCancel como causa; o agente encerrando (SIGTERM) não: o backup em pasta
	// usa isso para manter a pasta provisória e continuar dela depois (0.0.74)
	ctx, cancelCause := context.WithCancelCause(parent)
	cancel := func() { cancelCause(nil) }
	c.mu.Lock()
	c.running[r.uid] = func(bool) { cancel() }
	// a etapa de um job com várias etapas também é ativa: sem isso, numa reconexão o Hello não a listava e o Server a
	// marcava como perdida ("o agente foi reiniciado") enquanto ela seguia rodando
	c.active[r.uid] = true
	c.mu.Unlock()
	defer func() {
		cancel()
		c.mu.Lock()
		delete(c.running, r.uid)
		delete(c.busyJobs, r.spec.JobId)
		delete(c.active, r.uid)
		delete(c.lastProg, r.uid)
		c.mu.Unlock()
	}()

	started := c.now()
	var logs []*pb.LogLine
	seq := 0
	var lmu sync.Mutex
	logf := func(level, f string, a ...any) {
		lmu.Lock()
		defer lmu.Unlock()
		if seq >= maxLogLines {
			return
		}
		seq++
		txt := fmt.Sprintf(f, a...)
		if seq == maxLogLines {
			txt = "(log truncado: limite de linhas atingido)"
		}
		logs = append(logs, &pb.LogLine{Seq: int32(seq), UnixMs: ms(c.now()), Level: level, Text: txt})
		c.log.Info(txt, "job", r.spec.Name, "nível", level)
	}
	// o pedido de cancelamento aparece no log na hora (a parada em si leva um instante)
	var once sync.Once
	c.mu.Lock()
	stop := func(keep bool) {
		once.Do(func() {
			if keep {
				logf("warn", "cancelamento pedido: interrompendo o backup (o que já foi copiado será mantido)…")
				cancelCause(ErrUserCancelKeep)
				return
			}
			logf("warn", "cancelamento pedido: interrompendo o backup (o que já foi copiado será apagado)…")
			cancelCause(ErrUserCancel)
		})
	}
	c.running[r.uid] = stop
	c.mu.Unlock()
	if keep, ok := c.takePreCancel(r.uid); ok { // pedido enquanto esperava na fila
		stop(keep)
	}
	flushed := 0
	// envia as linhas novas do log a cada 2 s para a interface mostrar o andamento ao vivo
	flushDone := make(chan struct{})
	flushCtx, stopFlush := context.WithCancel(ctx)
	defer stopFlush()
	base := &pb.RunReport{RunUid: r.uid, JobId: r.spec.JobId, Trigger: r.trigger, ScheduledForMs: ms(r.scheduledFor), StartedMs: ms(started), JobVersion: r.spec.Version, GroupUid: r.groupUID}
	start := proto.Clone(base).(*pb.RunReport)
	start.State = pb.RunReport_STARTED
	c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: start}})
	// andamento detalhado: a fase, quanto foi, o total, a velocidade e a estimativa (no máximo um envio por segundo)
	meter := NewMeter(func(st ProgressState) {
		c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: progressReport(base, st)}})
		if r.onProgress != nil {
			r.onProgress(st)
		}
	})
	ctx = WithMeter(ctx, meter)

	go func() {
		defer close(flushDone)
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				lmu.Lock()
				fresh := logs[flushed:]
				flushed = len(logs)
				lmu.Unlock()
				if len(fresh) > 0 {
					pr := proto.Clone(base).(*pb.RunReport)
					pr.State, pr.Logs = pb.RunReport_PROGRESS, append([]*pb.LogLine(nil), fresh...)
					c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: pr}})
				}
			case <-flushCtx.Done():
				return
			}
		}
	}()
	logf("info", "iniciando o job %q (%s)", r.spec.Name, r.trigger)
	loc, err := time.LoadLocation(r.spec.Timezone)
	if err != nil {
		loc = time.UTC
	}
	job := FilesJob{Name: r.spec.Name, Prefix: specPrefix(r.spec), Paths: r.spec.Paths, Excludes: r.spec.Excludes, Subdir: r.spec.DestSubdir, Keep: int(r.spec.Keep), SkipRetention: true}
	switch r.spec.Kind {
	case "database":
		job.DB = r.spec.Db
	case "mikrotik":
		job.Mikrotik = r.spec.Mikrotik
		if job.Mikrotik == nil {
			job.Mikrotik = &pb.MikrotikSpec{} // runMikrotik explica o que falta
		}
	}
	// incremental: full no dia marcado (ou quando não há base confiável); nos outros dias, só o que mudou
	var plan *incPlan
	var prevSnap *Snapshot
	chainBroken := false // a cadeia anterior perdeu arquivos: este vira full e a execução termina com aviso
	sig := ""
	if (r.spec.Kind == "files" || r.spec.Kind == "") && r.spec.BackupMode == ModeIncremental && c.st != nil {
		sig = jobSig(c.cfg.HostRoot, r.spec.Paths, r.spec.Excludes)
		prevSnap = c.st.LoadSnapshot(r.spec.JobId)
		local := started.In(loc)
		plan = &incPlan{day: local.Format("2006-01-02")}
		if r.mode == RunInc {
			logf("info", "incremental pedido manualmente")
		}
		if full, why := needFull(prevSnap, sig, local, int(r.spec.FullWeekday), r.mode); full {
			logf("info", "backup full: %s", why)
			plan.manual = r.mode == RunFull
		} else if isDirBackup(prevSnap.Last) != (r.spec.Format == FormatDir) {
			logf("info", "backup full: o formato do job mudou (.tar.gz ↔ pasta)")
		} else if !bkname.Owns(prevSnap.Last, job.prefix()) {
			// a restauração monta a cadeia pelo prefixo do nome: um incremental com outro prefixo não acharia o full
			logf("info", "backup full: o nome do agente ou do job mudou (os arquivos passam a se chamar %s_…): começa uma cadeia nova", job.prefix())
		} else if cc, cerr := c.checkChainIfArchive(ctx, r.spec, prevSnap); cerr == nil && len(cc.missing) > 0 {
			logf("warn", "backup full: %s", cc.brokenReason())
			chainBroken = true
		} else if why, missing := c.checkCopiesChain(ctx, r.spec, prevSnap, logf); missing {
			logf("warn", "backup full: %s", why)
		} else {
			if cerr != nil {
				logf("warn", "não foi possível conferir se a cadeia ainda está no destino (%v): segue o incremental", cerr)
			}
			plan.base = prevSnap
			logf("info", "backup incremental (cadeia iniciada em %s, base %s)", prevSnap.Chain, prevSnap.Last)
		}
		job.inc = plan
	}
	switch r.spec.Kind {
	case "database":
		meter.Phase(PhaseDumping, "", UnitItems, 0)
	case "mikrotik":
		meter.Phase(PhaseExporting, "", "", 0)
	default:
		if r.spec.Format == FormatDir {
			meter.Phase(PhaseCopyFiles, "", UnitBytes, 0) // em pasta: nada é compactado (0.0.73)
		} else {
			meter.Phase(PhaseArchiving, "", UnitBytes, 0)
		}
	}
	var res Result
	if perr := c.policyCheck(r.spec); perr != nil {
		err = perr
	} else if r.spec.Format == FormatDir && (r.spec.Kind == "files" || r.spec.Kind == "") {
		// backup em pasta: os arquivos vão abertos para o destino (a pasta local ou o storage), sem .tar.gz
		res, err = c.runDirJob(ctx, r.spec, job, loc, started, c.progressHooksAs(base, logf, PhaseCopyFiles, planKind(job)))
	} else if d := r.spec.Dest; d != nil && d.Direct && r.spec.CloudAccountId != 0 {
		// modo direto: o .tar.gz vai em fluxo para o storage, sem arquivo no agente
		var cfg netdest.Config
		if cfg, err = destConfig(d); err == nil {
			logf("info", "gravando direto no storage %s (%s), sem cópia no agente", cfg.Type, cfg.Label())
			var t *netdest.Target
			if t, err = netdest.OpenTarget(ctx, cfg, c.destEnv(), d.Folder); err == nil {
				job.out = &directOut{t: t, job: netdest.Job{Folder: d.Folder, Keep: int(d.Keep), KeepDays: int(d.KeepDays), Now: c.now().UTC(),
					Progress: destProgress(meter, false, cfg.Label())}}
				res, err = c.runExec(ctx, job, loc, started, base, logf)
				t.Close()
			}
		}
	} else {
		res, err = c.runExec(ctx, job, loc, started, base, logf)
	}

	if chainBroken && err == nil {
		res.Warnings++ // alguém (ou algo) apagou backups: merece notificação
	}

	cloudStatus, cloudErr := "none", error(nil)
	var cinfo CloudInfo
	where := struct{ short, long string }{"nuvem", "a nuvem"}
	if r.spec.Dest != nil {
		where.short, where.long = "storage", "o storage"
	}
	if err == nil && res.Stored != nil {
		st := res.Stored
		cloudStatus, cinfo = "ok", CloudInfo{Path: st.Path, Hash: st.Hash, VerifiedBy: st.VerifiedBy, Retention: st.Retention}
		logf("info", "storage: %s (verificado por %s)", cinfo.Path, cinfo.VerifiedBy)
		for _, l := range cinfo.Retention {
			logf("info", "storage: %s", l)
		}
	} else if err == nil && r.spec.CloudAccountId != 0 {
		logf("info", "enviando para %s (%s)", where.long, r.spec.CloudFolder)
		cinfo, cloudErr = c.upload(ctx, r.spec, r.uid, res, Hooks{Logf: logf}, nil)
		if cloudErr == nil {
			cloudStatus = "ok"
			logf("info", "%s: %s (verificado por %s)", where.short, cinfo.Path, cinfo.VerifiedBy)
			for _, l := range cinfo.Retention {
				logf("info", "%s: %s", where.short, l)
			}
			if cinfo.SpaceWarn != "" { // aviso antecipado (0.0.100): o backup está salvo, mas o próximo pode não caber
				logf("warn", "%s: %s", where.short, cinfo.SpaceWarn)
				res.Warnings++
			}
		} else if ctx.Err() == nil {
			cloudStatus = "failed"
			logf("error", "envio para %s falhou: %v", where.long, cloudErr)
		}
	}
	var copies []*pb.CopyResult
	copyWarn := false
	if err == nil && ctx.Err() == nil && res.Stored == nil && res.OutputPath != "" && len(r.spec.Copies) > 0 {
		var spaceWarns int
		copies, spaceWarns = c.sendCopies(ctx, r.spec, r.uid, res, logf)
		if !copiesOK(copies) && ctx.Err() == nil {
			copyWarn = res.Warnings == 0 // o aviso é só das cópias (um reenvio bem-sucedido o desfaz)
			res.Warnings++               // o backup está no storage principal, mas falta em alguma cópia
		}
		if spaceWarns > 0 { // a nuvem de alguma cópia está ficando sem espaço (0.0.100): não é desfeito por um reenvio
			copyWarn = false
			res.Warnings += spaceWarns
		}
		if ctx.Err() != nil && cloudErr == nil {
			cloudErr = ctx.Err() // cancelado durante as cópias
		}
	}
	if err == nil && ctx.Err() == nil {
		// o arquivo do agente só sai quando o storage principal e todas as cópias o têm conferido
		c.localRetention(res, int(r.spec.Keep), cloudStatus == "ok" && copiesOK(copies), logf)
	}

	fin := proto.Clone(base).(*pb.RunReport)
	fin.State, fin.FinishedMs = pb.RunReport_FINISHED, ms(c.now())
	fin.BytesSource, fin.BytesOutput, fin.Files, fin.Sha256, fin.OutputName = res.BytesSource, res.BytesOutput, res.Files, res.SHA256, res.OutputName
	fin.CloudStatus, fin.CloudPath, fin.CloudHash, fin.CloudVerifiedBy = cloudStatus, cinfo.Path, cinfo.Hash, cinfo.VerifiedBy
	fin.Copies = copies
	fin.BackupKind = ModeFull
	if (r.spec.Kind == "files" || r.spec.Kind == "") && err != nil {
		fin.BackupKind = planKind(job) // a falha mantém o tipo previsto (0.0.77)
	}
	if res.Kind != "" {
		fin.BackupKind = res.Kind
	}
	if err != nil {
		// uma falha mostra o que chegou a ser feito: o que faltar no resultado vem do último andamento (0.0.77)
		c.mu.Lock()
		lp, ok := c.lastProg[r.uid]
		c.mu.Unlock()
		if ok {
			fin.BytesSource = max(fin.BytesSource, lp.BytesSource)
			fin.BytesOutput = max(fin.BytesOutput, lp.BytesOutput)
			fin.Files = max(fin.Files, lp.Files)
		}
	}
	switch {
	case (err != nil || cloudErr != nil) && ctx.Err() != nil && parent.Err() == nil:
		fin.Status, fin.Error = "canceled", "cancelado pelo usuário"
		c.canceledOutput(res, errors.Is(context.Cause(ctx), ErrUserCancelKeep), logf)
		logf("warn", "backup cancelado")
	case (err != nil || cloudErr != nil) && parent.Err() != nil:
		return nil // o agente está encerrando: sem relatório; o próximo início recupera pelo horário (se dentro da janela)
	case err != nil:
		fin.Status, fin.Error = "failed", err.Error()
		logf("error", "falhou: %v", err)
	case cloudErr != nil:
		fin.Status, fin.Error = "failed", "o backup local foi concluído e conferido, mas o envio para "+where.long+" falhou: "+cloudErr.Error()
		logf("error", "o arquivo local foi preservado em %s", c.shownPath(res.OutputPath))
	case res.Partial != "":
		// o arquivo foi gerado, conferido e enviado, mas falta parte do conteúdo: é falha (ninguém pode achar que está completo)
		fin.Status, fin.Error = "failed", res.Partial
		logf("error", "falhou: o backup foi salvo e conferido, mas está INCOMPLETO")
	case res.Warnings > 0:
		fin.Status = "warning"
		if copyWarn && cloudStatus == "ok" {
			fin.Error = CopyWarnPrefix + failedCopies(copies)
		}
		logf("warn", "concluído com %d aviso(s)", res.Warnings)
	default:
		fin.Status = "ok"
		logf("info", "concluído com sucesso em %s", c.now().Sub(started).Round(time.Second))
	}
	// um backup incompleto (bancos que falharam) ainda guarda o que salvou: precisa do catálogo para ser restaurado
	kept := fin.Status == "ok" || fin.Status == "warning" || (res.Partial != "" && err == nil && cloudErr == nil && ctx.Err() == nil)
	if c.st != nil && res.DBs != nil && res.OutputName != "" && kept {
		if err := c.st.SaveDBContents(r.spec.JobId, res.OutputName, res.DBs); err != nil {
			logf("warn", "não foi possível guardar a lista de bancos do backup: %v", err)
		}
	}
	// catálogo do backup (navegar, versões e restaurar selecionados): também só quando terminou bem
	if c.st != nil && res.Snapshot != nil && res.OutputName != "" && kept {
		if err := c.st.SaveCatalog(r.spec.JobId, res.OutputName, res.Snapshot); err != nil {
			logf("warn", "não foi possível guardar o catálogo do backup: %v", err)
		}
	}
	// o retrato só vale quando a execução terminou bem (arquivo e storage conferidos)
	if plan != nil && res.Snapshot != nil && (fin.Status == "ok" || fin.Status == "warning") {
		snap := res.Snapshot
		snap.Sig = sig
		if plan.base == nil {
			snap.FullDay = plan.day
		} else {
			snap.FullDay = plan.base.FullDay
		}
		if err := c.st.SaveSnapshot(r.spec.JobId, snap); err != nil {
			logf("warn", "não foi possível guardar o retrato do backup (o próximo será full): %v", err)
			c.st.DropSnapshot(r.spec.JobId)
		}
	}
	stopFlush()
	<-flushDone
	lmu.Lock()
	fin.Logs = logs
	lmu.Unlock()
	c.deliver(fin)
	return fin
}

// canceledOutput trata o arquivo local de um backup cancelado que já estava pronto e conferido (o cancelamento chegou no
// envio ao storage ou nas cópias): fica, se o usuário pediu para manter o que já foi copiado; senão, é apagado (0.0.98).
// Um arquivo pela metade não chega aqui: o executor já o apagou (não serve para restaurar).
func (c *Core) canceledOutput(res Result, keep bool, logf func(level, f string, a ...any)) {
	if res.OutputPath == "" || res.Stored != nil {
		return
	}
	if _, err := os.Stat(res.OutputPath); err != nil {
		return
	}
	if keep {
		logf("info", "o arquivo local, completo e conferido, fica guardado como pedido: %s", c.shownPath(res.OutputPath))
		return
	}
	if err := os.RemoveAll(res.OutputPath); err != nil {
		logf("warn", "não foi possível apagar o arquivo local %s: %v", c.shownPath(res.OutputPath), err)
		return
	}
	logf("info", "o arquivo local deste backup foi apagado, como pedido")
}

// runExec roda o executor informando o andamento da compactação.
func (c *Core) runExec(ctx context.Context, job FilesJob, loc *time.Location, started time.Time, base *pb.RunReport, logf func(level, f string, a ...any)) (Result, error) {
	return c.exec(ctx, job, loc, started, c.progressHooksAs(base, logf, PhaseArchiving, planKind(job)))
}

// planKind é o tipo previsto do backup (full ou incremental), mostrado desde o início da execução (0.0.77).
func planKind(job FilesJob) string {
	if job.inc != nil && job.inc.base != nil {
		return ModeIncremental
	}
	return ModeFull
}

// progressHooksAs envia o andamento à interface enquanto o backup roda: bytes, itens, o tipo (full ou incremental) e o
// nome do arquivo ou da pasta (0.0.77), na fase informada (o backup em pasta copia, não compacta). O último andamento
// fica guardado para o relatório de uma falha não sair em branco.
func (c *Core) progressHooksAs(base *pb.RunReport, logf func(level, f string, a ...any), phase, kind string) Hooks {
	return Hooks{Logf: logf, Progress: func(p Result) {
		pr := proto.Clone(base).(*pb.RunReport)
		pr.State, pr.Phase, pr.BytesSource, pr.BytesOutput, pr.Files = pb.RunReport_PROGRESS, phase, p.BytesSource, p.BytesOutput, p.Files
		pr.BackupKind, pr.OutputName = kind, p.OutputName
		c.mu.Lock()
		c.lastProg[base.RunUid] = p
		c.mu.Unlock()
		c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_RunReport{RunReport: pr}})
	}}
}

// localRetention aplica a retenção local depois do fim do backup. Com keep=0 (só faz sentido com nuvem) o arquivo local
// é apagado depois que a nuvem o confirmou; se o envio falhou, o arquivo local fica.
func (c *Core) localRetention(res Result, keep int, cloudOK bool, logf func(level, f string, a ...any)) {
	if res.OutputPath == "" {
		return
	}
	if keep <= 0 {
		if cloudOK {
			if os.Remove(res.OutputPath) == nil {
				logf("info", "cópia local removida (a nuvem tem o arquivo verificado)")
			}
			return
		}
		keep = 1
	}
	if removed := ApplyRetention(res.DestDir, res.Prefix, keep); len(removed) > 0 {
		logf("info", "retenção local (manter %d): %d cópia(s) antiga(s) removida(s)", keep, len(removed))
	}
}

// ActiveRuns lista as execuções enfileiradas ou em andamento (enviada no Hello).
func (c *Core) ActiveRuns() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.active))
	for u := range c.active {
		out = append(out, u)
	}
	return out
}

// ---------------------------------------------------------------- nuvem

func (c *Core) waiter(id string) chan *pb.ServerMessage {
	ch := make(chan *pb.ServerMessage, 1)
	c.mu.Lock()
	c.waiters[id] = ch
	c.mu.Unlock()
	return ch
}

func (c *Core) dropWaiter(id string) {
	c.mu.Lock()
	delete(c.waiters, id)
	c.mu.Unlock()
}

func (c *Core) deliverWaiter(id string, m *pb.ServerMessage) {
	c.mu.Lock()
	ch := c.waiters[id]
	c.mu.Unlock()
	if ch != nil {
		select {
		case ch <- m:
		default:
		}
	}
}

func (c *Core) OnUploadSession(m *pb.UploadSession) {
	c.deliverWaiter(m.RequestId, &pb.ServerMessage{Body: &pb.ServerMessage_UploadSession{UploadSession: m}})
}

func (c *Core) OnUploadVerdict(m *pb.UploadVerdict) {
	c.deliverWaiter(m.RequestId, &pb.ServerMessage{Body: &pb.ServerMessage_UploadVerdict{UploadVerdict: m}})
}

// ask envia a mensagem (criada por mk com um request_id novo) e espera a resposta; reenvia se a conexão cair, por até maxWait.
func (c *Core) ask(ctx context.Context, maxWait time.Duration, mk func(id string) *pb.AgentMessage) (*pb.ServerMessage, error) {
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		id := auth.NewUUID()
		ch := c.waiter(id)
		if !c.trySend(mk(id)) {
			c.dropWaiter(id)
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			continue
		}
		select {
		case m := <-ch:
			c.dropWaiter(id)
			return m, nil
		case <-time.After(2 * time.Minute):
			c.dropWaiter(id)
		case <-ctx.Done():
			c.dropWaiter(id)
			return nil, ctx.Err()
		}
	}
	return nil, errors.New("o Server não respondeu (sem conexão com o canal dos agentes)")
}

// uploadToCloud: pede a sessão ao Server, envia direto à nuvem, informa o resultado e recebe a conferência.
func (c *Core) uploadToCloud(ctx context.Context, spec *pb.JobSpec, runUID string, res Result, h Hooks, progress func(pct int)) (CloudInfo, error) {
	var info CloudInfo
	if res.OutputPath == "" {
		return info, errors.New("arquivo de backup não encontrado")
	}
	if spec.Dest != nil { // destino de rede: quem envia, confere e aplica a retenção é este agente
		return c.sendToDest(ctx, spec, res, h, progress)
	}
	var up uploader.Result
	var sess *pb.UploadSession
	for attempt := 0; attempt < 2; attempt++ { // a segunda tentativa só acontece se a sessão expirar
		m, err := c.ask(ctx, 15*time.Minute, func(id string) *pb.AgentMessage {
			return &pb.AgentMessage{Body: &pb.AgentMessage_UploadRequest{UploadRequest: &pb.UploadRequest{RequestId: id, RunUid: runUID, JobId: spec.JobId, FileName: res.OutputName, Size: res.BytesOutput, CopyId: spec.CopyId}}}
		})
		if err != nil {
			return info, err
		}
		sess = m.GetUploadSession()
		if sess == nil || !sess.Ok {
			msg := "o Server recusou o envio"
			if sess != nil && sess.Error != "" {
				msg = sess.Error
			}
			return info, errors.New(msg)
		}
		h.log("info", "sessão de upload aberta; enviando %s", HumanBytes(res.BytesOutput))
		opt := c.httpc.opt
		mt, ph, detail := MeterFrom(ctx), PhaseUploading, ""
		if spec.CopyId != 0 {
			ph, detail = PhaseCopying, mt.State().Detail
		}
		mt.Phase(ph, detail, UnitBytes, res.BytesOutput)
		opt.Progress = func(sent, total int64) {
			mt.Set(sent)
			if progress != nil && total > 0 {
				progress(int(sent * 100 / total))
			}
		}
		up, err = uploader.Upload(ctx, uploader.Session{Protocol: sess.Protocol, URL: sess.Url, ChunkSize: sess.ChunkSize, Token: sess.Token, Path: sess.UploadPath}, res.OutputPath, opt)
		if err == nil {
			break
		}
		if errors.Is(err, uploader.ErrMismatch) { // segue para o Server, que confere de novo e apaga o arquivo ruim
			h.log("error", "%v; pedindo ao Server para conferir e descartar", err)
			break
		}
		if errors.Is(err, uploader.ErrSessionExpired) && attempt == 0 {
			h.log("warn", "a sessão de upload expirou; abrindo outra")
			continue
		}
		return info, err
	}
	h.log("info", "envio concluído; aguardando a conferência do Server")
	if m := MeterFrom(ctx); m != nil {
		ph := PhaseRemoteCheck
		if spec.CopyId != 0 {
			ph = PhaseCopyCheck
		}
		m.Phase(ph, "conferência feita pelo Server na nuvem", "", 0)
	}
	m, err := c.ask(ctx, 10*time.Minute, func(id string) *pb.AgentMessage {
		return &pb.AgentMessage{Body: &pb.AgentMessage_UploadDone{UploadDone: &pb.UploadDone{RequestId: id, RunUid: runUID, JobId: spec.JobId, FileName: res.OutputName,
			Size: up.Digest.Size, Md5: up.Digest.MD5, Sha1: up.Digest.SHA1, Quickxor: up.Digest.QuickXor, Sha256: up.Digest.SHA256, DropboxHash: up.Digest.Dropbox, RemoteId: up.RemoteID, Ok: true, CopyId: spec.CopyId}}}
	})
	if err != nil {
		return info, err
	}
	v := m.GetUploadVerdict()
	if v == nil || !v.Ok {
		msg := "o Server não confirmou o arquivo na nuvem"
		if v != nil && v.Message != "" {
			msg = v.Message
		}
		return info, errors.New(msg)
	}
	return CloudInfo{Path: v.RemotePath, Hash: v.RemoteHash, VerifiedBy: v.VerifiedBy, Retention: v.RetentionLog, SpaceWarn: v.SpaceWarning}, nil
}

// SetUploadOptions ajusta o cliente de upload (tentativas, espera entre tentativas); usado em testes.
func (c *Core) SetUploadOptions(o uploader.Options) { c.httpc.opt = o }

// PathAllowed diz se p é uma das pastas permitidas ou está dentro de uma delas (lista vazia = tudo permitido).
func PathAllowed(allowed []string, p string) bool {
	if len(allowed) == 0 {
		return true
	}
	p = path.Clean("/" + strings.TrimPrefix(p, "/"))
	for _, a := range allowed {
		a = path.Clean("/" + strings.TrimPrefix(strings.TrimSpace(a), "/"))
		if a == "/" || p == a || strings.HasPrefix(p, a+"/") {
			return true
		}
	}
	return false
}

// artifactDirs reúne as pastas de backup local escolhidas nos jobs deste agente, para o que há de gerado nelas ficar fora
// das origens (inclusive quando um job salva a pasta onde outro grava).
func (c *Core) artifactDirs() []ArtifactDir {
	c.mu.Lock()
	specs := make([]*pb.JobSpec, 0, len(c.jobs))
	for _, j := range c.jobs {
		specs = append(specs, j)
	}
	c.mu.Unlock()
	var out []ArtifactDir
	for _, j := range specs {
		if strings.HasPrefix(j.DestSubdir, "/") {
			if p, err := c.localDir(j.DestSubdir); err == nil {
				out = append(out, ArtifactDir{Path: p, Prefix: specPrefix(j)})
			}
		}
		// storage "pasta local" com caminho escolhido: os backups enviados para lá também ficam fora das origens
		if j.Dest != nil && j.Dest.Type == netdest.TypeLocal {
			if cfg, err := destConfig(j.Dest); err == nil && cfg.Normalize() == nil && cfg.Path != "" {
				if p, err := c.localDir(cfg.Path); err == nil {
					if folder, err := netdest.CleanPath(j.Dest.Folder); err == nil {
						out = append(out, ArtifactDir{Path: filepath.Join(p, filepath.FromSlash(cfg.BasePath), filepath.FromSlash(folder)), Prefix: specPrefix(j)})
					}
				}
			}
		}
	}
	return out
}

// ContainerAllowed confere o nome do contêiner com os padrões permitidos (lista vazia = qualquer um).
func ContainerAllowed(patterns []string, name string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, p := range patterns {
		if ok, _ := path.Match(strings.TrimSpace(p), name); ok {
			return true
		}
	}
	return false
}

func (c *Core) policyCheck(spec *pb.JobSpec) error {
	if spec.Kind == "database" {
		if spec.Db != nil && spec.Db.Mode == "docker" && !ContainerAllowed(c.cfg.AllowedContainers, spec.Db.Container) {
			return fmt.Errorf("este agente não tem permissão para acessar o contêiner %q (CORUJA_ALLOWED_CONTAINERS)", spec.Db.Container)
		}
		return nil
	}
	for _, p := range spec.Paths {
		if !PathAllowed(c.cfg.AllowedPaths, p) {
			return fmt.Errorf("o caminho %q não é permitido por este agente (CORUJA_ALLOWED_PATHS)", p)
		}
	}
	return nil
}

// progressReport monta o relatório de andamento de uma execução a partir do estado do Meter.
func progressReport(base *pb.RunReport, st ProgressState) *pb.RunReport {
	pr := proto.Clone(base).(*pb.RunReport)
	pr.State, pr.Phase, pr.ProgressPct = pb.RunReport_PROGRESS, st.Phase, int32(st.Pct)
	pr.ProgressDone, pr.ProgressTotal, pr.ProgressUnit, pr.PhaseDetail = st.Done, st.Total, st.Unit, st.Detail
	pr.ProgressRate, pr.ProgressEtaS, pr.StepIndex, pr.StepCount = st.Rate, st.ETA, int32(st.Step), int32(st.Steps)
	return pr
}
