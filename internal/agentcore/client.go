package agentcore

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/AprendendoLinux/corujabackup/internal/enroll"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/tlsutil"
	"github.com/AprendendoLinux/corujabackup/internal/version"
)

// Credentials é o que o agente guarda depois de matriculado (arquivo agent.json, permissão 600).
type Credentials struct {
	Server      string `json:"server,omitempty"` // só de versões antigas (antes da 0.0.17 o agente discava o Server)
	Fingerprint string `json:"fingerprint"`
	AgentID     int64  `json:"agent_id"`
	Credential  string `json:"credential"`
	// TokenHash identifica o token usado nesta matrícula (0.0.59): um token diferente no ambiente ou no arquivo de
	// configuração é um token novo, que permite a rematrícula automática. Vazio nas matrículas anteriores.
	TokenHash string `json:"token_hash,omitempty"`
}

// ListenConfig descreve como o agente espera o Server: ele escuta numa porta e o Server conecta nele.
type ListenConfig struct {
	Addr      string // ex.: ":23847"
	Token     string // token de matrícula (só na primeira vez)
	TokenFile string // arquivo de onde veio o token (agente local do Server): relido a cada conexão até a matrícula
	// TokenRead, se definido, substitui TokenFile: relê o token (ex.: TOKEN do coruja-agent.conf do pacote); TokenWhere
	// diz de onde, para o log.
	TokenRead  func() string
	TokenWhere string
	StatePath  string // onde a credencial fica gravada
}

// oneShot entrega ao gRPC a conexão já aberta pelo Server (uma única vez: sem ela, a sessão termina).
func oneShot(c net.Conn) func(context.Context, string) (net.Conn, error) {
	var used atomic.Bool
	return func(context.Context, string) (net.Conn, error) {
		if used.Swap(true) {
			return nil, errors.New("conexão encerrada: aguardando o Server conectar de novo")
		}
		return c, nil
	}
}

// Listen recebe as conexões do Server. Cada uma só vira sessão se o TLS provar que do outro lado está o Server certo
// (impressão digital fixada, vinda do token de matrícula). A primeira conexão faz a matrícula; as seguintes usam a
// credencial gravada. Uma conexão nova substitui a anterior.
//
// Com TokenFile (ou TokenRead), o token é relido a cada conexão: se o Server reiniciou antes da matrícula, ele gravou
// ali um token novo e o antigo deixou de valer; depois da matrícula, um token novo ali permite a rematrícula.
//
// Rematrícula automática (0.0.59): com uma credencial gravada e um token que este agente ainda não usou,
//   - se quem conecta tem o certificado do token e não o da credencial (Server reinstalado, ou outro Server), o agente
//     se matricula de novo na hora;
//   - se é o mesmo Server, o agente usa a credencial e só recorre ao token quando o Server a recusa (o agente foi
//     excluído e cadastrado de novo, ou revogado). Assim um token antigo esquecido na stack não mexe num agente que
//     está funcionando.
//
// Um token que o Server recusa (já usado, expirado ou cancelado) não é tentado de novo até mudar.
func Listen(ctx context.Context, log *slog.Logger, cfg ListenConfig, st *Credentials, core *Core) error {
	if st == nil {
		if _, err := enroll.Parse(cfg.Token); err != nil {
			return err
		}
	}
	read, where := cfg.TokenRead, cfg.TokenWhere // de onde reler o token
	if read == nil && cfg.TokenFile != "" {
		read, where = func() string { return ReadTokenFile(cfg.TokenFile) }, cfg.TokenFile
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("não foi possível escutar em %s: %w", cfg.Addr, err)
	}
	go func() { <-ctx.Done(); _ = ln.Close() }()
	log.Info("aguardando o Server conectar", "porta", cfg.Addr)

	var mu sync.Mutex
	cur := st
	tok := strings.TrimSpace(cfg.Token)
	var stopCur context.CancelFunc
	revoked := false                // o Server revogou a credencial atual
	rejected := false               // o Server recusou a credencial atual (revogada ou o agente não existe mais)
	refused := ""                   // hash do token que o Server recusou na matrícula (não é tentado de novo)
	slots := make(chan struct{}, 4) // limita handshakes simultâneos (conexões de estranhos não esgotam o agente)
	lastWarn := time.Time{}
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			time.Sleep(200 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = raw.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			mu.Lock()
			if read != nil {
				if t := read(); t != "" && t != tok {
					if _, err := enroll.Parse(t); err == nil {
						tok = t
						log.Info("token de matrícula novo no arquivo: usando o novo", "arquivo", where)
					}
				}
			}
			creds, token := cur, tok
			p := plan(creds, token, refused)
			wasRejected := rejected
			if revoked && !p.fresh {
				mu.Unlock()
				_ = raw.Close()
				return
			}
			mu.Unlock()
			_ = raw.SetDeadline(time.Now().Add(15 * time.Second))
			tc := tls.Client(raw, tlsutil.PinnedConfig(p.pins...))
			if err := tc.HandshakeContext(ctx); err != nil {
				_ = raw.Close()
				mu.Lock()
				if time.Since(lastWarn) > time.Minute { // conexões de estranhos não enchem o log
					lastWarn = time.Now()
					log.Warn("conexão recusada: não é o Server deste agente (ou o certificado do Server mudou: configure o token de um agente novo, gerado no painel, e o agente se matricula de novo sozinho)", "de", raw.RemoteAddr().String(), "erro", err.Error())
				}
				mu.Unlock()
				return
			}
			_ = raw.SetDeadline(time.Time{})
			peer := ""
			if cs := tc.ConnectionState(); len(cs.PeerCertificates) > 0 {
				peer = tlsutil.FingerprintDER(cs.PeerCertificates[0].Raw)
			}
			cc, err := grpc.NewClient("passthrough:///coruja-server",
				grpc.WithTransportCredentials(insecure.NewCredentials()), // o TLS (com pinning) já foi feito acima, nesta mesma conexão
				grpc.WithContextDialer(oneShot(tc)),
				grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 30 * time.Second, Timeout: 10 * time.Second, PermitWithoutStream: true}))
			if err != nil {
				_ = tc.Close()
				return
			}
			defer cc.Close()
			if p.enrollNow(peer, wasRejected) {
				nc, err := enrollOver(ctx, cc, token, p.tokenFP)
				switch {
				case err == nil:
					nc.TokenHash = p.tokenHash
					if err := SaveCredentials(cfg.StatePath, nc); err != nil {
						log.Error("não foi possível gravar a credencial (a pasta de dados é gravável?)", "erro", err.Error())
						return
					}
					if creds == nil {
						log.Info("matrícula concluída", "agente", nc.AgentID)
					} else {
						log.Info("matriculado de novo com o token novo: a matrícula anterior foi substituída", "agente_anterior", creds.AgentID, "agente", nc.AgentID)
					}
					mu.Lock()
					cur, creds = nc, nc
					revoked, rejected = false, false
					mu.Unlock()
				case creds == nil:
					log.Error("matrícula recusada", "erro", err.Error())
					return
				default:
					if c := status.Code(err); c == codes.PermissionDenied || c == codes.InvalidArgument {
						mu.Lock()
						refused = p.tokenHash
						mu.Unlock()
						log.Warn("o Server recusou o token configurado (já usado, expirado ou cancelado): ele não será tentado de novo; para matricular de novo, gere um agente novo no painel e use o token dele", "erro", status.Convert(err).Message())
					} else {
						log.Error("rematrícula falhou; tento de novo na próxima conexão", "erro", err.Error())
					}
					if !tlsutil.MatchFingerprint(peer, creds.Fingerprint) || wasRejected {
						return
					}
				}
			}
			sctx, cancel := context.WithCancel(ctx)
			mu.Lock()
			if stopCur != nil {
				stopCur() // a conexão nova substitui a anterior
			}
			stopCur = cancel
			mu.Unlock()
			defer cancel()
			wasRevoked, err := session(sctx, ctx, log, creds, core, cc)
			if c := status.Code(err); wasRevoked || c == codes.Unauthenticated || c == codes.PermissionDenied {
				mu.Lock()
				rejected = true
				fresh := plan(cur, tok, refused).fresh
				if (wasRevoked || c == codes.PermissionDenied) && !fresh {
					revoked = true
				}
				mu.Unlock()
				switch {
				case fresh:
					log.Warn("o Server recusou a credencial deste agente (excluído ou revogado no painel): matriculo de novo com o token configurado na próxima conexão")
				case wasRevoked || c == codes.PermissionDenied:
					log.Error("este agente foi revogado no Server; recusando novas conexões (configure o token de um agente novo, gerado no painel, e ele se matricula de novo sozinho)")
				default:
					log.Error("o Server não reconhece a credencial deste agente (ele foi excluído no painel?): configure o token de um agente novo, gerado no painel, e ele se matricula de novo sozinho")
				}
				return
			}
			if err != nil && sctx.Err() == nil {
				log.Warn("canal encerrado; aguardando o Server conectar de novo", "erro", err.Error())
			}
		}()
	}
}

// enrollPlan diz, para uma conexão, quais certificados aceitar e quando usar o token.
type enrollPlan struct {
	pins      []string // impressões digitais aceitas no TLS
	fresh     bool     // há um token que este agente ainda não usou (nem teve recusado)
	tokenFP   string
	tokenHash string
	credFP    string
}

func plan(creds *Credentials, token, refused string) enrollPlan {
	var p enrollPlan
	if creds != nil {
		p.credFP = creds.Fingerprint
		p.pins = append(p.pins, creds.Fingerprint)
	}
	if tk, err := enroll.Parse(token); err == nil {
		p.tokenFP, p.tokenHash = tk.Fingerprint, tk.Hash()
		p.fresh = creds == nil || (p.tokenHash != creds.TokenHash && p.tokenHash != refused)
		if p.fresh && p.tokenFP != p.credFP {
			p.pins = append(p.pins, p.tokenFP)
		}
	}
	return p
}

// enrollNow: matricular nesta conexão? Sem credencial, sempre; com ela, só com um token novo e se quem conectou é o
// Server do token e não o da credencial, ou se esse Server já recusou a credencial.
func (p enrollPlan) enrollNow(peer string, rejected bool) bool {
	if !p.fresh || !tlsutil.MatchFingerprint(peer, p.tokenFP) {
		return false
	}
	return p.credFP == "" || rejected || !tlsutil.MatchFingerprint(peer, p.credFP)
}

// ReadTokenFile lê o token de matrícula entregue pelo Server num arquivo ("" se o arquivo não existe ou está vazio).
func ReadTokenFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func enrollOver(ctx context.Context, cc *grpc.ClientConn, token, fp string) (*Credentials, error) {
	host, _ := os.Hostname()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := pb.NewAgentServiceClient(cc).Enroll(cctx, &pb.EnrollRequest{
		Token: token, Hostname: host, Os: runtime.GOOS, Arch: runtime.GOARCH, AgentVersion: version.Version})
	if err != nil {
		return nil, err
	}
	return &Credentials{Fingerprint: fp, AgentID: resp.AgentId, Credential: resp.Credential}, nil
}

// session conduz um canal. ctx termina com o canal; base é o contexto do agente (ações e consultas em andamento não
// são interrompidas quando o Server reconecta).
func session(ctx, base context.Context, log *slog.Logger, st *Credentials, core *Core, conn *grpc.ClientConn) (revoked bool, err error) {
	sctx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(ctx, "authorization", fmt.Sprintf("Bearer %d.%s", st.AgentID, st.Credential)))
	defer cancel()
	stream, err := pb.NewAgentServiceClient(conn).Connect(sctx)
	if err != nil {
		return false, err
	}
	host, _ := os.Hostname()
	if err := stream.Send(&pb.AgentMessage{Body: &pb.AgentMessage_Hello{Hello: &pb.Hello{
		AgentVersion: version.Version, Hostname: host, Os: runtime.GOOS, Arch: runtime.GOARCH, DockerAvailable: dockerAvailable(), ActiveRuns: core.ActiveRuns()}}}); err != nil {
		if errors.Is(err, io.EOF) { // o Server encerrou o canal (ex.: credencial recusada): o motivo vem no Recv
			_, err = stream.Recv()
		}
		return false, err
	}
	var smu sync.Mutex // stream.Send não é seguro em paralelo (batimentos x relatórios de backup)
	safeSend := func(m *pb.AgentMessage) error {
		pb.FixUTF8(m) // nome de arquivo em Latin-1 no log ou no andamento não pode derrubar o canal
		smu.Lock()
		defer smu.Unlock()
		return stream.Send(m)
	}
	core.SetSender(func(m *pb.AgentMessage) bool { return safeSend(m) == nil })
	defer core.SetSender(nil)
	auth := fmt.Sprintf("Bearer %d.%s", st.AgentID, st.Credential)
	core.SetDownloader(func(c context.Context) (grpc.ClientStreamingClient[pb.DownloadChunk, pb.DownloadDone], error) {
		return pb.NewAgentServiceClient(conn).Download(metadata.AppendToOutgoingContext(c, "authorization", auth))
	})
	defer core.SetDownloader(nil)
	core.SetFetcher(func(c context.Context, req *pb.FetchRequest) (grpc.ServerStreamingClient[pb.FetchChunk], error) {
		return pb.NewAgentServiceClient(conn).FetchBackup(metadata.AppendToOutgoingContext(c, "authorization", auth), req)
	})
	defer core.SetFetcher(nil)
	in := make(chan *pb.ServerMessage)
	rerr := make(chan error, 1)
	go func() {
		for {
			m, err := stream.Recv()
			if err != nil {
				rerr <- err
				return
			}
			in <- m
		}
	}()
	interval := 15 * time.Second
	tick := time.NewTicker(interval)
	defer tick.Stop()
	sendHB := func() error {
		return safeSend(&pb.AgentMessage{Body: &pb.AgentMessage_Heartbeat{Heartbeat: &pb.Heartbeat{
			UnixMs: time.Now().UnixMilli(), UptimeSeconds: uptime(), Load1: load1()}}})
	}
	for {
		select {
		case m := <-in:
			switch {
			case m.GetWelcome() != nil:
				w := m.GetWelcome()
				log.Info("conectado ao Server", "versão_do_server", w.ServerVersion)
				if s := time.Duration(w.HeartbeatSeconds) * time.Second; s >= 5*time.Second && s != interval {
					interval = s
					tick.Reset(interval)
				}
				go core.Replay() // reenvia resultados que ficaram na fila local
			case m.GetSyncJobs() != nil:
				core.SyncJobs(m.GetSyncJobs().Jobs)
			case m.GetRunNow() != nil:
				rn := m.GetRunNow()
				mode := RunByRule
				switch {
				case rn.ForceFull:
					mode = RunFull
				case rn.ForceIncremental:
					mode = RunInc
				}
				core.EnqueueRun(rn.JobId, rn.RunUid, "manual", time.Time{}, mode)
			case m.GetCancelRun() != nil:
				core.Cancel(m.GetCancelRun().RunUid, m.GetCancelRun().KeepPartial)
			case m.GetAction() != nil:
				core.HandleAction(base, m.GetAction())
			case m.GetRpc() != nil:
				rpc := m.GetRpc()
				go func() { _ = safeSend(core.HandleRPC(base, rpc)) }()
			case m.GetUploadSession() != nil:
				core.OnUploadSession(m.GetUploadSession())
			case m.GetUploadVerdict() != nil:
				core.OnUploadVerdict(m.GetUploadVerdict())
			case m.GetReportAck() != nil:
				core.Ack(m.GetReportAck().RunUid)
			case m.GetRevoked() != nil:
				log.Error("revogado pelo Server", "motivo", m.GetRevoked().Reason)
				return true, nil
			}
		case err := <-rerr:
			return false, err
		case <-tick.C:
			if err := sendHB(); err != nil {
				return false, err
			}
		case <-ctx.Done():
			_ = stream.CloseSend()
			return false, nil
		}
	}
}

func dockerAvailable() bool {
	_, err := os.Stat("/var/run/docker.sock")
	return err == nil
}

func uptime() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return int64(v)
}

func load1() float64 {
	f, err := os.Open("/proc/loadavg")
	if err != nil {
		return 0
	}
	defer f.Close()
	var v float64
	line, _ := bufio.NewReader(f).ReadString('\n')
	if fs := strings.Fields(line); len(fs) > 0 {
		v, _ = strconv.ParseFloat(fs[0], 64)
	}
	return v
}

func LoadCredentials(p string) (*Credentials, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var s Credentials
	if err := json.Unmarshal(b, &s); err != nil || s.AgentID == 0 || s.Credential == "" || s.Fingerprint == "" {
		return nil, fmt.Errorf("arquivo de estado inválido")
	}
	return &s, nil
}

func SaveCredentials(p string, s *Credentials) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
