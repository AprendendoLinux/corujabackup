package agentsrv

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/enroll"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/testutil"
	"github.com/AprendendoLinux/corujabackup/internal/tlsutil"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// remServer é um Server que disca no agente (como em produção); cert próprio = "instalação" própria.
type remServer struct {
	fp     string
	cancel context.CancelFunc
}

func startDialing(t *testing.T, st *store.Store, agentAddr string) *remServer {
	t.Helper()
	cert, err := tlsutil.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := NewDialer(func(context.Context) ([]store.DialTarget, error) {
		return []store.DialTarget{{Address: agentAddr}}, nil
	})
	d.Every = 200 * time.Millisecond
	go d.Run(ctx)
	go New(st, "test").Serve(ctx, d, cert)
	t.Cleanup(cancel)
	return &remServer{fp: tlsutil.Fingerprint(cert), cancel: cancel}
}

func (r *remServer) token(t *testing.T, st *store.Store, name string) string {
	t.Helper()
	tok, _ := enroll.New(r.fp)
	p, _ := enroll.Parse(tok)
	if err := st.CreateEnrollToken(context.Background(), p.Hash(), name, 0, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return tok
}

// runAgent sobe o agente (como depois de reiniciar o contêiner com o token do ambiente) e devolve como pará-lo.
func runAgent(t *testing.T, addr, dir, token string, log *syncBuf) func() {
	t.Helper()
	stPath := filepath.Join(dir, "agent.json")
	creds, _ := agentcore.LoadCredentials(stPath)
	state, err := agentcore.NewState(filepath.Join(dir, "estado"))
	if err != nil {
		t.Fatal(err)
	}
	lg := slog.New(slog.NewTextHandler(log, nil))
	core := agentcore.New(agentcore.Config{HostRoot: dir, HostWriteRoot: dir, BackupDir: filepath.Join(dir, "backups")}, state, lg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := agentcore.Listen(ctx, lg, agentcore.ListenConfig{Addr: addr, Token: token, StatePath: stPath}, creds, core); err != nil {
			t.Error(err)
		}
	}()
	stop := func() { cancel(); <-done }
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			stop()
		}
	})
	return stop
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second) // o discador espera até 15 s entre tentativas
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("tempo esgotado esperando: %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func credsOf(dir string) *agentcore.Credentials {
	c, _ := agentcore.LoadCredentials(filepath.Join(dir, "agent.json"))
	return c
}

func online(st *store.Store, id int64, since time.Time) func() bool {
	return func() bool {
		a, err := st.AgentByID(context.Background(), id)
		return err == nil && a.LastSeenAt != nil && !a.LastSeenAt.Before(since.Add(-time.Second))
	}
}

func TestRematriculaAutomatica(t *testing.T) {
	st := store.New(testutil.DB(t))
	ctx := context.Background()
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	dir := t.TempDir()
	log := &syncBuf{}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("log do agente:\n" + log.String())
		}
	})

	// 1) matrícula normal
	a := startDialing(t, st, addr)
	tokA := a.token(t, st, "srv-a")
	stop := runAgent(t, addr, dir, tokA, log)
	waitFor(t, "matrícula inicial", func() bool { return credsOf(dir) != nil })
	c1 := credsOf(dir)
	if c1.TokenHash == "" || !tlsutil.MatchFingerprint(a.fp, c1.Fingerprint) {
		t.Fatalf("credencial sem o hash do token ou com o certificado errado: %+v", c1)
	}
	waitFor(t, "sessão com a credencial", func() bool { return strings.Contains(log.String(), "conectado ao Server") })

	// 2) token antigo (já usado) continua no ambiente: reiniciar não mexe em nada
	stop()
	since := time.Now()
	stop = runAgent(t, addr, dir, tokA, log)
	waitFor(t, "agente de volta com a mesma credencial", online(st, c1.AgentID, since))
	time.Sleep(time.Second)
	if c := credsOf(dir); c.AgentID != c1.AgentID {
		t.Fatalf("o token antigo trocou a matrícula: %d -> %d", c1.AgentID, c.AgentID)
	}

	// 3) Server reinstalado (certificado novo): com o token do Server novo, o agente se matricula de novo na hora
	stop()
	a.cancel()
	b := startDialing(t, st, addr)
	tokB := b.token(t, st, "srv-b")
	stop = runAgent(t, addr, dir, tokB, log)
	waitFor(t, "rematrícula no Server novo", func() bool { c := credsOf(dir); return c != nil && c.AgentID != c1.AgentID })
	c2 := credsOf(dir)
	if !tlsutil.MatchFingerprint(b.fp, c2.Fingerprint) {
		t.Fatalf("a credencial nova não fixou o certificado do Server novo")
	}
	waitFor(t, "online no Server novo", online(st, c2.AgentID, time.Now()))

	// 4) mesmo Server: agente excluído no painel e cadastrado de novo. A credencial é recusada e o token novo entra
	if err := st.DeleteAgent(ctx, c2.AgentID); err != nil {
		t.Fatal(err)
	}
	tokC := b.token(t, st, "srv-c")
	stop()
	stop = runAgent(t, addr, dir, tokC, log)
	waitFor(t, "rematrícula depois de excluído", func() bool { c := credsOf(dir); return c != nil && c.AgentID != c2.AgentID })
	c3 := credsOf(dir)
	waitFor(t, "online depois da rematrícula", online(st, c3.AgentID, time.Now()))
	if !strings.Contains(log.String(), "matriculado de novo com o token novo") {
		t.Fatal("faltou o aviso de rematrícula no log")
	}

	// 5) revogado, com o token desta matrícula no ambiente: nada a tentar, o agente recusa as conexões
	if err := st.RevokeAgent(ctx, c3.AgentID); err != nil {
		t.Fatal(err)
	}
	stop()
	stop = runAgent(t, addr, dir, tokC, log)
	waitFor(t, "agente recusando conexões", func() bool { return strings.Contains(log.String(), "este agente foi revogado no Server") })

	// 6) revogado, com um token já usado (de outra matrícula): tenta uma vez, desiste dele e recusa as conexões
	stop()
	before := strings.Count(log.String(), "este agente foi revogado no Server")
	_ = runAgent(t, addr, dir, tokB, log)
	waitFor(t, "token recusado", func() bool { return strings.Contains(log.String(), "o Server recusou o token configurado") })
	waitFor(t, "recusando conexões de novo", func() bool { return strings.Count(log.String(), "este agente foi revogado no Server") > before })
	time.Sleep(2 * time.Second)
	if n := strings.Count(log.String(), "o Server recusou o token configurado"); n != 1 {
		t.Fatalf("o token recusado foi tentado %d vezes", n)
	}
	if c := credsOf(dir); c.AgentID != c3.AgentID {
		t.Fatalf("a credencial mudou sem token válido")
	}
}
