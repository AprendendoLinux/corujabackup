// Package agentsrv implementa o serviço gRPC que os agentes usam: matrícula e canal permanente.
package agentsrv

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"io"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/cloudmgr"
	"github.com/AprendendoLinux/corujabackup/internal/enroll"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/ratelimit"
	"github.com/AprendendoLinux/corujabackup/internal/secrets"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const HeartbeatSeconds = 15

// idleNanos: sem mensagem do agente por tanto tempo (60 s), o canal é encerrado. Atômico só para os testes poderem mudar.
var idleNanos = func() *atomic.Int64 { var v atomic.Int64; v.Store(int64(60 * time.Second)); return &v }()

func idleTimeout() time.Duration { return time.Duration(idleNanos.Load()) }

// SetIdleTimeoutForTest muda o tempo sem sinal que encerra o canal (só para testes de outros pacotes) e devolve o anterior.
func SetIdleTimeoutForTest(d time.Duration) time.Duration {
	return time.Duration(idleNanos.Swap(int64(d)))
}

type conn struct {
	cancel context.CancelFunc
	since  time.Time
	send   chan *pb.ServerMessage
}

// CloudService é o que o canal precisa da camada de nuvem (implementada por cloudmgr.Manager).
type CloudService interface {
	OpenUpload(ctx context.Context, j *store.Job, fileName string, size int64) (*cloudmgr.Upload, error)
	VerifyAndRetain(ctx context.Context, j *store.Job, fileName string, size int64, h cloudmgr.Hashes, now time.Time) cloudmgr.Verdict
	DestConfig(ctx context.Context, accountID int64) (*netdest.Config, error)
	JobDest(ctx context.Context, j store.Job) (*netdest.Config, error) // equipamento + acesso + local do job
	OpenRange(ctx context.Context, accountID int64, folder, name string, off, n int64) (io.ReadCloser, int64, error)
}

// Notifier recebe o aviso de que uma execução terminou (para enviar notificações).
type Notifier interface {
	OnRunFinished(ctx context.Context, runID int64)
}

type Server struct {
	pb.UnimplementedAgentServiceServer
	Notify        Notifier
	Box           *secrets.Box
	Cloud         CloudService
	Store         *store.Store
	ServerVersion string
	Limiter       *ratelimit.Limiter // freia tentativas de matrícula por IP
	Dialer        *Dialer            // conexões abertas pelo Server com os agentes

	mu     sync.Mutex
	online map[int64]*conn

	rpcMu      sync.Mutex
	rpcWaiters map[string]chan *pb.RpcResult
}

var ErrOffline = errors.New("o agente está offline")

// ErrOutOfScope: o pedido veio de um usuário que não enxerga este agente (equipes, 0.0.87). É a segunda proteção: as
// rotas da API já barram o que é de fora.
var ErrOutOfScope = errors.New("agente não encontrado")

// SpecFromJob converte um job do banco na definição enviada ao agente.
func SpecFromJob(j store.Job) *pb.JobSpec {
	return &pb.JobSpec{JobId: j.ID, Name: j.Name, Kind: j.Kind, Enabled: j.Enabled, Cron: j.Cron, Timezone: j.Timezone,
		Paths: j.Paths, Excludes: j.Excludes, DestSubdir: j.DestSubdir, Keep: int32(j.Keep), Version: int32(j.Version),
		CloudFolder: j.CloudFolder, BackupMode: j.BackupMode, FullWeekday: int32(j.FullWeekday), Format: j.Format, StepLabel: j.StepLabel}
}

// specFor monta a definição do job enviada ao agente (decifrando a configuração de banco, se houver).
func (s *Server) specFor(j store.Job) *pb.JobSpec {
	sp := SpecFromJob(j)
	{
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		sp.FilePrefix = s.Store.JobFilePrefix(ctx, &j) // nome dos arquivos: <agente>_<job> (agentes antigos ignoram)
		cancel()
	}
	if j.CloudAccountID != nil {
		sp.CloudAccountId = *j.CloudAccountID
		if s.Cloud != nil { // destino de rede: o agente precisa da configuração (cifrada no Server, protegida pelo TLS)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if d, err := s.Cloud.JobDest(ctx, j); err != nil {
				slog.Error("não foi possível ler o destino do job", "job", j.Name, "erro", err.Error())
			} else if d != nil {
				b, _ := json.Marshal(d)
				sp.Dest = &pb.DestSpec{Type: d.Type, Config: b, Folder: j.CloudFolder, Keep: int32(j.CloudKeep), KeepDays: int32(j.CloudKeepDays), Direct: j.CloudDirect}
			}
		}
	}
	if j.CloudAccountID != nil && s.Cloud != nil {
		sp.Copies = s.copySpecs(j)
	}
	if j.Kind == "mikrotik" {
		if c, err := j.OpenMikrotik(s.Box); err == nil && c != nil {
			sp.Mikrotik = &pb.MikrotikSpec{Host: c.Host, Port: int32(c.Port), User: c.User, Password: c.Password, PrivateKey: c.PrivateKey, HostKey: c.HostKey,
				Export: c.Export, ExportSensitive: c.ExportSensitive, Binary: c.Binary, BackupPassword: c.BackupPassword}
		} else if err != nil {
			slog.Error("não foi possível decifrar a configuração do roteador", "job", j.Name, "erro", err.Error())
		}
	}
	if j.Kind == "database" {
		if cfg, err := j.OpenDB(s.Box); err == nil && cfg != nil {
			sp.Db = &pb.DbSpec{Engine: cfg.Engine, Mode: cfg.Mode, Container: cfg.Container, Host: cfg.Host, Port: int32(cfg.Port), User: cfg.User,
				Password: cfg.Password, AuthDb: cfg.AuthDB, Databases: cfg.Databases, ExcludeDatabases: cfg.ExcludeDatabases,
				SslSkipVerify: cfg.SSLSkipVerify, RestoreTest: cfg.RestoreTest, RestoreImage: cfg.RestoreImage}
		} else if err != nil {
			slog.Error("não foi possível decifrar a configuração do banco", "job", j.Name, "erro", err.Error())
		}
	}
	return sp
}

// copySpecs monta as cópias em outros storages do job (0.0.47): as dele ou, numa etapa, as do principal. Só no formato
// .tar.gz e sem a gravação direta (o Server já recusa outra combinação ao salvar; aqui é a segunda trava).
func (s *Server) copySpecs(j store.Job) []*pb.CopySpec {
	if j.Format == "dir" || j.CloudDirect {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := s.Store.CopiesOf(ctx, &j)
	if err != nil {
		slog.Error("não foi possível ler as cópias do job", "job", j.Name, "erro", err.Error())
		return nil
	}
	var out []*pb.CopySpec
	for _, c := range list {
		vj := j.WithCopy(c)
		cs := &pb.CopySpec{CopyId: c.ID, CloudAccountId: c.CloudAccountID, CloudFolder: vj.CloudFolder}
		if acc, err := s.Store.GetCloud(ctx, c.CloudAccountID); err == nil {
			cs.Label = acc.Name
		}
		d, err := s.Cloud.JobDest(ctx, vj)
		if err != nil {
			slog.Error("não foi possível ler o storage da cópia", "job", j.Name, "cópia", c.ID, "erro", err.Error())
			continue
		}
		if d != nil {
			b, _ := json.Marshal(d)
			cs.Dest = &pb.DestSpec{Type: d.Type, Config: b, Folder: vj.CloudFolder, Keep: int32(vj.CloudKeep), KeepDays: int32(vj.CloudKeepDays)}
		}
		out = append(out, cs)
	}
	return out
}

func (s *Server) enqueue(agentID int64, m *pb.ServerMessage) error {
	s.mu.Lock()
	c := s.online[agentID]
	s.mu.Unlock()
	if c == nil {
		return ErrOffline
	}
	select {
	case c.send <- m:
		return nil
	case <-time.After(3 * time.Second):
		return errors.New("fila do agente cheia")
	}
}

// PushJobs envia o conjunto completo de jobs do agente (se estiver online). Sem efeito se estiver offline: ele
// recebe tudo ao reconectar.
func (s *Server) PushJobs(ctx context.Context, agentID int64) {
	jobs, err := s.Store.JobsForAgent(ctx, agentID)
	if err != nil {
		return
	}
	specs := make([]*pb.JobSpec, 0, len(jobs))
	byID := map[int64]*pb.JobSpec{}
	// servidor pausado (em manutenção, 0.0.70): os jobs vão sem agenda; "Executar agora" continua funcionando
	a, _ := s.Store.AgentByID(ctx, agentID)
	for _, j := range jobs {
		sp := s.specFor(j)
		if a.Paused() {
			sp.Enabled = false
		}
		specs = append(specs, sp)
		byID[j.ID] = sp
	}
	// job com várias etapas: o principal leva os ids das etapas, na ordem
	steps := append([]store.Job(nil), jobs...)
	sort.SliceStable(steps, func(a, b int) bool { return steps[a].StepPos < steps[b].StepPos })
	for _, j := range steps {
		if j.ParentID != nil {
			if p := byID[*j.ParentID]; p != nil {
				p.Steps = append(p.Steps, j.ID)
			}
		}
	}
	_ = s.enqueue(agentID, &pb.ServerMessage{Body: &pb.ServerMessage_SyncJobs{SyncJobs: &pb.SyncJobs{Jobs: specs}}})
}

// RunNow pede ao agente que execute o job agora (ErrOffline se ele não estiver conectado).
func (s *Server) RunNow(agentID, jobID int64, runUID, mode string) error {
	return s.enqueue(agentID, &pb.ServerMessage{Body: &pb.ServerMessage_RunNow{RunNow: &pb.RunNow{JobId: jobID, RunUid: runUID, ForceFull: mode == "full", ForceIncremental: mode == "incremental"}}})
}

// CancelRun pede ao agente que interrompa a execução; keep: manter o que já foi copiado (agentes 0.0.98+).
func (s *Server) CancelRun(agentID int64, runUID string, keep bool) error {
	return s.enqueue(agentID, &pb.ServerMessage{Body: &pb.ServerMessage_CancelRun{CancelRun: &pb.CancelRun{RunUid: runUID, KeepPartial: keep}}})
}

func reportFrom(agentID int64, r *pb.RunReport) store.Report {
	ms := func(v int64) time.Time {
		if v <= 0 {
			return time.Time{}
		}
		return time.UnixMilli(v).UTC()
	}
	out := store.Report{UID: r.RunUid, JobID: r.JobId, AgentID: agentID, Trigger: r.Trigger, ScheduledFor: ms(r.ScheduledForMs),
		Final: r.State == pb.RunReport_FINISHED, Started: r.State == pb.RunReport_STARTED || r.StartedMs > 0,
		Status: r.Status, StartedAt: ms(r.StartedMs), FinishedAt: ms(r.FinishedMs), BytesSource: r.BytesSource, BytesOutput: r.BytesOutput,
		Files: r.Files, SHA256: clip(r.Sha256, 64), OutputName: clip(r.OutputName, 255), Error: clip(r.Error, 4000),
		Phase: clip(r.Phase, 20), ProgressPct: int(r.ProgressPct), CloudStatus: r.CloudStatus, CloudPath: clip(r.CloudPath, 700),
		CloudHash: clip(r.CloudHash, 100), CloudVerifiedBy: clip(r.CloudVerifiedBy, 12), BackupKind: r.BackupKind, GroupUID: clip(r.GroupUid, 36)}
	// andamento detalhado (agentes 0.0.60+): só quando o agente informa algo além da fase
	if r.State == pb.RunReport_PROGRESS && r.Phase != "" && (r.ProgressDone > 0 || r.ProgressTotal > 0 || r.PhaseDetail != "" || r.StepCount > 0) {
		unit := r.ProgressUnit
		if unit != "bytes" && unit != "items" {
			unit = ""
		}
		out.Progress = &store.Progress{Done: max(r.ProgressDone, 0), Total: max(r.ProgressTotal, 0), Unit: unit, Detail: clip(r.PhaseDetail, 200),
			Rate: max(r.ProgressRate, 0), ETA: max(r.ProgressEtaS, 0), Step: int(max(r.StepIndex, 0)), Steps: int(max(r.StepCount, 0))}
	}
	// pulada (0.0.77): não rodou porque a anterior do job ainda rodava. Agentes antigos a relatavam como falha "pulado: …"
	if out.Final && out.Status == "failed" && strings.HasPrefix(out.Error, "pulado:") {
		out.Status = "skipped"
	}
	switch out.Status {
	case "ok", "warning", "failed", "canceled", "skipped":
	default:
		if out.Final {
			out.Status = "failed"
		}
	}
	for i, c := range r.Copies {
		if i >= store.MaxCopies*2 {
			break
		}
		out.Copies = append(out.Copies, store.RunCopy{CopyID: c.CopyId, Label: clip(c.Label, 200), Status: c.Status, Path: clip(c.Path, 1024),
			Hash: clip(c.Hash, 255), VerifiedBy: clip(c.VerifiedBy, 40), Error: clip(c.Error, 2000)})
	}
	for i, l := range r.Logs {
		if i >= 3000 {
			break
		}
		lv := l.Level
		if lv != "warn" && lv != "error" {
			lv = "info"
		}
		out.Logs = append(out.Logs, store.RunLog{Seq: int(l.Seq), At: ms(l.UnixMs), Level: lv, Text: l.Text})
	}
	return out
}

func New(st *store.Store, version string) *Server {
	return &Server{Store: st, ServerVersion: version, Limiter: ratelimit.New(10, 10*time.Minute), online: map[int64]*conn{}, rpcWaiters: map[string]chan *pb.RpcResult{}}
}

// Online diz quais agentes têm o canal aberto agora.
func (s *Server) Online() map[int64]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int64]time.Time, len(s.online))
	for id, c := range s.online {
		out[id] = c.since
	}
	return out
}

// Revoke avisa o agente e derruba o canal dele.
func (s *Server) Revoke(id int64, reason string) {
	s.mu.Lock()
	c := s.online[id]
	s.mu.Unlock()
	if c == nil {
		return
	}
	select {
	case c.send <- &pb.ServerMessage{Body: &pb.ServerMessage_Revoked{Revoked: &pb.Revoked{Reason: reason}}}:
	default:
	}
	time.AfterFunc(500*time.Millisecond, c.cancel)
}

// Listen sobe o gRPC com TLS 1.3 em addr e bloqueia até ctx terminar.
func (s *Server) Listen(ctx context.Context, addr string, cert tls.Certificate) error {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, lis, cert)
}

func (s *Server) Serve(ctx context.Context, lis net.Listener, cert tls.Certificate) error {
	gs := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})),
		grpc.MaxRecvMsgSize(1<<20),
		grpc.ConnectionTimeout(20*time.Second), // o handshake TLS de uma conexão discada não pode ficar pendurado
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true}),
		// o Server também testa a conexão: se o outro lado sumir sem fechar (queda de rede, firewall que esqueceu a
		// conexão), o transporte cai em menos de um minuto em vez de esperar o TCP desistir (de 15 a 30 minutos)
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 30 * time.Second, Timeout: 20 * time.Second}),
	)
	pb.RegisterAgentServiceServer(gs, s)
	go func() {
		<-ctx.Done()
		done := make(chan struct{})
		go func() { gs.GracefulStop(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			gs.Stop()
		}
	}()
	return gs.Serve(lis)
}

// closeDialed fecha a conexão discada pelo Server por onde chegou este contexto (nada nas conexões recebidas).
func closeDialed(ctx context.Context) {
	if p, ok := peer.FromContext(ctx); ok {
		if da, ok := p.Addr.(*DialedAddr); ok && da.close != nil {
			da.close()
		}
	}
}

// closeDialedAfter fecha a conexão discada depois de d (o tempo de o gRPC entregar o status ao agente).
func closeDialedAfter(ctx context.Context, d time.Duration) {
	if p, ok := peer.FromContext(ctx); ok {
		if da, ok := p.Addr.(*DialedAddr); ok && da.close != nil {
			time.AfterFunc(d, da.close)
		}
	}
}

// markConnected avisa o discador que a conexão deste contexto virou uma sessão autenticada.
func (s *Server) markConnected(ctx context.Context) {
	if s.Dialer == nil {
		return
	}
	if p, ok := peer.FromContext(ctx); ok {
		if da, ok := p.Addr.(*DialedAddr); ok {
			s.Dialer.connected(da.Target)
		}
	}
}

func peerIP(ctx context.Context) string {
	if p, ok := peer.FromContext(ctx); ok {
		if h, _, err := net.SplitHostPort(p.Addr.String()); err == nil {
			return h
		}
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Enroll troca o token de matrícula (uso único) por uma credencial do agente.
func (s *Server) Enroll(ctx context.Context, req *pb.EnrollRequest) (*pb.EnrollResponse, error) {
	ip := peerIP(ctx)
	if !s.Limiter.Allow(ip) {
		return nil, status.Error(codes.ResourceExhausted, "muitas tentativas; aguarde alguns minutos")
	}
	tk, err := enroll.Parse(req.Token)
	if err != nil {
		s.Limiter.Fail(ip)
		return nil, status.Error(codes.InvalidArgument, "token de matrícula inválido")
	}
	secret, err := auth.RandomToken(32)
	if err != nil {
		return nil, status.Error(codes.Internal, "falha ao gerar a credencial")
	}
	a, err := s.Store.Enroll(ctx, tk.Hash(), clip(req.Hostname, 255), clip(req.Os, 40), clip(req.Arch, 20), clip(req.AgentVersion, 40), ip, auth.SHA256Hex(secret))
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.Limiter.Fail(ip)
		s.Store.Audit(ctx, 0, "", "agent.enroll_denied", "token inválido, expirado ou já usado", ip)
		return nil, status.Error(codes.PermissionDenied, "token inválido, expirado ou já utilizado")
	case errors.Is(err, store.ErrDuplicate):
		return nil, status.Error(codes.AlreadyExists, "já existe um agente com esse nome")
	case err != nil:
		slog.Error("matrícula falhou", "erro", err.Error())
		return nil, status.Error(codes.Internal, "erro interno")
	}
	s.Limiter.Reset(ip)
	s.Store.Audit(ctx, 0, "", "agent.enrolled", fmt.Sprintf("%s (%s)", a.Name, a.Hostname), ip)
	slog.Info("agente matriculado", "id", a.ID, "nome", a.Name)
	return &pb.EnrollResponse{AgentId: a.ID, Credential: secret, ServerVersion: s.ServerVersion}, nil
}

func (s *Server) authenticate(ctx context.Context) (*store.Agent, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	v := md.Get("authorization")
	if len(v) == 0 || !strings.HasPrefix(v[0], "Bearer ") {
		return nil, status.Error(codes.Unauthenticated, "credencial ausente")
	}
	idStr, secret, ok := strings.Cut(strings.TrimPrefix(v[0], "Bearer "), ".")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if !ok || err != nil || secret == "" {
		return nil, status.Error(codes.Unauthenticated, "credencial inválida")
	}
	ip := peerIP(ctx)
	if !s.Limiter.Allow("auth:" + ip) {
		return nil, status.Error(codes.ResourceExhausted, "muitas tentativas")
	}
	a, err := s.Store.AgentByID(ctx, id)
	want := ""
	if err == nil {
		want = a.CredentialHash
	}
	// comparação em tempo constante mesmo quando o agente não existe
	okCred := subtle.ConstantTimeCompare([]byte(auth.SHA256Hex(secret)), []byte(want)) == 1
	if err != nil || !okCred {
		s.Limiter.Fail("auth:" + ip)
		return nil, status.Error(codes.Unauthenticated, "credencial inválida")
	}
	if a.RevokedAt != nil {
		return nil, status.Error(codes.PermissionDenied, "este agente foi revogado")
	}
	return a, nil
}

// Connect é o canal permanente: o agente se identifica (Hello) e envia batimentos; o Server responde.
func (s *Server) Connect(stream pb.AgentService_ConnectServer) error {
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	// numa conexão discada pelo Server, a sessão é a razão de ela existir: quando a sessão acaba (sem sinal, substituída,
	// recusada), a conexão é fechada junto, e o discador volta a discar. Sem isso, depois de uma queda de rede, a conexão
	// morta continuava "aberta" até o TCP desistir, e o agente ficava offline esse tempo todo.
	refused := false
	defer func() {
		if refused { // a recusa precisa chegar ao agente (é por ela que ele se matricula de novo): fecha depois do status
			closeDialedAfter(ctx, 2*time.Second)
			return
		}
		closeDialed(ctx)
	}()
	a, err := s.authenticate(ctx)
	if err != nil {
		refused = true
		return err
	}
	ip := peerIP(ctx)

	first, err := recvWithTimeout(ctx, stream, 15*time.Second)
	if err != nil {
		return status.Error(codes.InvalidArgument, "esperava a mensagem Hello")
	}
	h := first.GetHello()
	if h == nil {
		return status.Error(codes.InvalidArgument, "a primeira mensagem deve ser Hello")
	}
	s.markConnected(ctx)
	_ = s.Store.TouchAgent(ctx, a.ID, clip(h.Hostname, 255), clip(h.Os, 40), clip(h.Arch, 20), clip(h.AgentVersion, 40), h.DockerAvailable, ip)

	if n, err := s.Store.FailStaleRuns(ctx, a.ID, h.ActiveRuns); err == nil && n > 0 {
		slog.Warn("execuções perdidas durante a reinicialização do agente", "agente", a.ID, "quantidade", n)
	}
	c := &conn{cancel: cancel, since: time.Now(), send: make(chan *pb.ServerMessage, 8)}
	s.mu.Lock()
	if old := s.online[a.ID]; old != nil {
		old.cancel() // uma conexão por agente: a nova substitui a antiga
	}
	s.online[a.ID] = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.online[a.ID] == c {
			delete(s.online, a.ID)
		}
		s.mu.Unlock()
	}()
	slog.Info("agente conectado", "id", a.ID, "nome", a.Name, "ip", ip)

	if err := stream.Send(&pb.ServerMessage{Body: &pb.ServerMessage_Welcome{Welcome: &pb.Welcome{ServerVersion: s.ServerVersion, HeartbeatSeconds: HeartbeatSeconds}}}); err != nil {
		return err
	}
	s.PushJobs(ctx, a.ID)
	// escritor: tudo o que o Server envia passa por aqui (stream.Send não é seguro em paralelo)
	errc := make(chan error, 1)
	go func() {
		for {
			select {
			case m := <-c.send:
				if err := stream.Send(m); err != nil {
					errc <- err
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	recv := make(chan *pb.AgentMessage)
	rerr := make(chan error, 1)
	go func() {
		for {
			m, err := stream.Recv()
			if err != nil {
				rerr <- err
				return
			}
			select {
			case recv <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	idle := time.NewTimer(idleTimeout())
	defer idle.Stop()
	for {
		select {
		case m := <-recv:
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(idleTimeout())
			if rr := m.GetRunReport(); rr != nil {
				finished, runID, err := s.Store.ApplyReportX(ctx, reportFrom(a.ID, rr))
				if err == nil && finished && s.Notify != nil && rr.GroupUid == "" { // etapas: quem avisa é a execução do job principal
					go s.Notify.OnRunFinished(context.WithoutCancel(ctx), runID)
				}
				if err != nil {
					slog.Warn("relatório de execução não gravado", "agente", a.ID, "execução", rr.RunUid, "erro", err.Error())
				}
				// confirma quando gravou ou quando o job não existe mais (reenviar não adiantaria); erro de banco => sem ack, o agente reenvia
				if rr.State == pb.RunReport_FINISHED && (err == nil || errors.Is(err, store.ErrNotFound)) {
					select {
					case c.send <- &pb.ServerMessage{Body: &pb.ServerMessage_ReportAck{ReportAck: &pb.ReportAck{RunUid: rr.RunUid}}}:
					default:
					}
				}
			}
			if al := m.GetActionLog(); al != nil {
				s.applyAction(ctx, a.ID, al)
			}
			if rr := m.GetRpcResult(); rr != nil {
				s.deliverRPC(rr)
			}
			if ur := m.GetUploadRequest(); ur != nil {
				go s.send(c, s.handleUploadRequest(ctx, a, ur))
			}
			if ud := m.GetUploadDone(); ud != nil {
				go s.send(c, s.handleUploadDone(ctx, a, ud))
			}
			if hb := m.GetHeartbeat(); hb != nil {
				_ = s.Store.Seen(ctx, a.ID)
				select {
				case c.send <- &pb.ServerMessage{Body: &pb.ServerMessage_Ack{Ack: &pb.Ack{UnixMs: time.Now().UnixMilli()}}}:
				default:
				}
			}
		case err := <-rerr:
			slog.Info("agente desconectado", "id", a.ID, "nome", a.Name)
			if status.Code(err) == codes.Canceled {
				return nil
			}
			return nil
		case err := <-errc:
			return err
		case <-idle.C:
			slog.Warn("agente sem sinal; encerrando o canal", "id", a.ID)
			return status.Error(codes.DeadlineExceeded, "sem batimentos")
		case <-ctx.Done():
			return nil
		}
	}
}

func recvWithTimeout(ctx context.Context, st pb.AgentService_ConnectServer, d time.Duration) (*pb.AgentMessage, error) {
	type r struct {
		m   *pb.AgentMessage
		err error
	}
	ch := make(chan r, 1)
	go func() { m, err := st.Recv(); ch <- r{m, err} }()
	select {
	case v := <-ch:
		return v.m, v.err
	case <-time.After(d):
		return nil, errors.New("tempo esgotado")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) send(c *conn, m *pb.ServerMessage) {
	select {
	case c.send <- m:
	case <-time.After(10 * time.Second):
	}
}

var backupNameRE = bkname.Any

// jobForUpload valida que o arquivo pedido pertence a um job deste agente que tem destino de nuvem, com nome no
// padrão do job (o agente não consegue gravar nomes arbitrários na nuvem).
func (s *Server) jobForUpload(ctx context.Context, a *store.Agent, jobID, copyID int64, fileName string) (*store.Job, error) {
	j, err := s.Store.GetJob(ctx, jobID)
	if err != nil || j.AgentID != a.ID {
		return nil, errors.New("job desconhecido para este agente")
	}
	if copyID != 0 { // cópia em outro storage: o mesmo caminho, com o storage da cópia
		c, err := s.Store.CopyOf(ctx, j, copyID)
		if err != nil {
			return nil, errors.New("esta cópia não existe mais no job (foi removida?)")
		}
		vj := j.WithCopy(*c)
		j = &vj
	}
	if j.CloudAccountID == nil || s.Cloud == nil {
		return nil, errors.New("este job não tem destino de nuvem")
	}
	if !backupNameRE.MatchString(fileName) || len(fileName) > 200 || !bkname.Owns(fileName, s.Store.JobFilePrefix(ctx, j)) {
		return nil, errors.New("nome de arquivo fora do padrão do job")
	}
	return j, nil
}

func (s *Server) handleUploadRequest(ctx context.Context, a *store.Agent, r *pb.UploadRequest) *pb.ServerMessage {
	deny := func(msg string) *pb.ServerMessage {
		return &pb.ServerMessage{Body: &pb.ServerMessage_UploadSession{UploadSession: &pb.UploadSession{RequestId: r.RequestId, Ok: false, Error: msg}}}
	}
	if r.Size <= 0 {
		return deny("tamanho inválido")
	}
	j, err := s.jobForUpload(ctx, a, r.JobId, r.CopyId, r.FileName)
	if err != nil {
		return deny(err.Error())
	}
	up, err := s.Cloud.OpenUpload(ctx, j, r.FileName, r.Size)
	if err != nil {
		slog.Warn("não foi possível abrir a sessão de upload", "agente", a.ID, "job", j.Name, "erro", err.Error())
		return deny(err.Error())
	}
	return &pb.ServerMessage{Body: &pb.ServerMessage_UploadSession{UploadSession: &pb.UploadSession{RequestId: r.RequestId, Ok: true,
		Protocol: up.Session.Protocol, Token: up.Session.Token, UploadPath: up.Session.Path, Url: up.Session.URL, ChunkSize: up.Session.ChunkSize, ExpiresUnixMs: up.Session.ExpiresAt.UnixMilli(), RemotePath: up.RemotePath}}}
}

func (s *Server) handleUploadDone(ctx context.Context, a *store.Agent, d *pb.UploadDone) *pb.ServerMessage {
	reply := func(v *pb.UploadVerdict) *pb.ServerMessage {
		v.RequestId = d.RequestId
		return &pb.ServerMessage{Body: &pb.ServerMessage_UploadVerdict{UploadVerdict: v}}
	}
	j, err := s.jobForUpload(ctx, a, d.JobId, d.CopyId, d.FileName)
	if err != nil {
		return reply(&pb.UploadVerdict{Ok: false, Message: err.Error()})
	}
	if !d.Ok {
		return reply(&pb.UploadVerdict{Ok: false, Message: "o agente relatou falha no envio: " + clip(d.Error, 500)})
	}
	v := s.Cloud.VerifyAndRetain(ctx, j, d.FileName, d.Size, cloudmgr.Hashes{QuickXor: d.Quickxor, SHA1: d.Sha1, MD5: d.Md5, Dropbox: d.DropboxHash}, time.Now().UTC())
	if !v.OK {
		slog.Warn("envio à nuvem não conferiu", "job", j.Name, "motivo", v.Message)
	}
	return reply(&pb.UploadVerdict{Ok: v.OK, Message: v.Message, VerifiedBy: v.VerifiedBy, RemotePath: v.RemotePath, RemoteHash: v.RemoteHash, RetentionLog: v.Retention, SpaceWarning: v.SpaceWarn})
}

// Call faz uma chamada com resposta ao agente (listar contêineres, testar banco...). ErrOffline se ele não estiver conectado.
func (s *Server) Call(ctx context.Context, agentID int64, kind string, payload []byte, timeout time.Duration) ([]byte, error) {
	if !store.ScopeFrom(ctx).Agent(agentID) {
		return nil, ErrOutOfScope
	}
	id := auth.NewUUID()
	ch := make(chan *pb.RpcResult, 1)
	s.rpcMu.Lock()
	s.rpcWaiters[id] = ch
	s.rpcMu.Unlock()
	defer func() {
		s.rpcMu.Lock()
		delete(s.rpcWaiters, id)
		s.rpcMu.Unlock()
	}()
	if err := s.enqueue(agentID, &pb.ServerMessage{Body: &pb.ServerMessage_Rpc{Rpc: &pb.Rpc{Id: id, Kind: kind, Payload: payload}}}); err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		if !r.Ok {
			return nil, errors.New(r.Error)
		}
		return r.Payload, nil
	case <-time.After(timeout):
		return nil, errors.New("o agente não respondeu a tempo")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) deliverRPC(r *pb.RpcResult) {
	s.rpcMu.Lock()
	ch := s.rpcWaiters[r.Id]
	s.rpcMu.Unlock()
	if ch != nil {
		select {
		case ch <- r:
		default:
		}
	}
}

// Action envia ao agente uma ação sobre um backup já feito (reenvio à nuvem, extração numa pasta).
func (s *Server) Action(agentID int64, act *pb.AgentAction) error {
	act.Id = auth.NewUUID()
	return s.enqueue(agentID, &pb.ServerMessage{Body: &pb.ServerMessage_Action{Action: act}})
}

// RestoreKindOf diz que tipo de restauração uma ação do agente é ("" = não é restauração: reenvio, índice...).
func RestoreKindOf(actionKind string) string {
	switch actionKind {
	case "restore_files":
		return store.RestoreFiles
	case "restore_db":
		return store.RestoreDatabase
	case "extract":
		return store.RestoreExtract
	case "download":
		return store.RestoreDownload
	case "restore_mikrotik":
		return store.RestoreMikrotik
	}
	return ""
}

func (s *Server) applyAction(ctx context.Context, agentID int64, al *pb.ActionLog) {
	ms := func(v int64) time.Time {
		if v <= 0 {
			return time.Now().UTC()
		}
		return time.UnixMilli(v).UTC()
	}
	res := store.ActionResult{RunUID: al.RunUid, Kind: al.Kind, State: al.State, Message: clip(al.Message, 500), CloudStatus: al.CloudStatus,
		CloudPath: clip(al.CloudPath, 700), CloudHash: clip(al.CloudHash, 100), CloudVerifiedBy: clip(al.CloudVerifiedBy, 12), CopyID: al.CopyId}
	for i, l := range al.Logs {
		if i >= 500 {
			break
		}
		lv := l.Level
		if lv != "warn" && lv != "error" {
			lv = "info"
		}
		res.Lines = append(res.Lines, store.RunLog{At: ms(l.UnixMs), Level: lv, Text: l.Text})
	}
	if al.Kind == "index" { // leitura do backup para montar a lista de arquivos (0.0.69): andamento para a tela do Restaurar
		applyIndex(agentID, al)
	}
	// restaurações com registro próprio (0.0.65): o log e o andamento vão para a restauração, não para o backup
	uid := al.ActionUid
	if uid == "" {
		if k := RestoreKindOf(al.Kind); k != "" {
			uid = s.Store.OpenRestoreUID(ctx, al.RunUid, agentID, k) // agente que não devolve o uid da ação
		}
	}
	if uid != "" {
		u := store.RestoreUpdate{State: al.State, Message: clip(al.Message, 4000), Lines: res.Lines, Phase: clip(al.Phase, 20), Pct: int(al.ProgressPct),
			Bytes: al.Bytes, Items: al.Items}
		if al.Phase != "" || al.ProgressDone > 0 || al.ProgressTotal > 0 {
			u.Progress = &store.Progress{Done: al.ProgressDone, Total: al.ProgressTotal, Unit: clip(al.ProgressUnit, 10), Detail: clip(al.PhaseDetail, 300),
				Rate: al.ProgressRate, ETA: al.ProgressEtaS}
		}
		if err := s.Store.ApplyRestore(ctx, agentID, uid, u); err == nil {
			if al.State == "ok" && al.HostKey != "" && al.Kind == "restore_mikrotik" {
				s.mikrotikKeyChanged(ctx, uid, al.HostKey)
			}
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			slog.Warn("andamento da restauração não gravado", "agente", agentID, "restauração", uid, "erro", err.Error())
			return
		}
	}
	owner := agentID
	if o, ok := runOwner(agentID, al.RunUid); ok { // restauração em outro servidor (0.0.65): o log vai para a execução de origem
		owner = o
	}
	if err := s.Store.ApplyActionLog(ctx, owner, res); err != nil {
		slog.Warn("log de ação não gravado", "agente", agentID, "execução", al.RunUid, "erro", err.Error())
	}
}
