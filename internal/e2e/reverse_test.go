package e2e

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/enroll"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/testutil"
	"github.com/AprendendoLinux/corujabackup/internal/tlsutil"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// startServer sobe um Server (só o canal dos agentes) que disca os endereços cadastrados no banco.
func startServer(t *testing.T, ctx context.Context, st *store.Store) (*agentsrv.Server, *agentsrv.Dialer, string) {
	t.Helper()
	cert, err := tlsutil.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := agentsrv.New(st, "teste")
	d := agentsrv.NewDialer(st.DialTargets)
	d.Every = 150 * time.Millisecond
	srv.Dialer = d
	go d.Run(ctx)
	go srv.Serve(ctx, d, cert)
	return srv, d, tlsutil.Fingerprint(cert)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("tempo esgotado esperando: " + what)
}

func agentNamed(st *store.Store, name string) *store.Agent {
	ags, _ := st.ListAgents(context.Background())
	for i := range ags {
		if ags[i].Name == name {
			return &ags[i]
		}
	}
	return nil
}

func TestConexaoInvertidaImpostorEReinicio(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := store.New(testutil.DB(t))
	_, _, fp := startServer(t, ctx, st)

	// 1) Um "Server" impostor, com outro certificado, conhece o endereço do agente e o disca primeiro: o agente recusa,
	//    porque a impressão digital fixada no token é a do Server verdadeiro.
	agentAddr := freeAddr(t)
	impCtx, stopImp := context.WithCancel(ctx)
	impStore := store.New(testutil.DB(t))
	impSrv, _, impFP := startServer(t, impCtx, impStore)
	impTok, _ := enroll.New(impFP)
	ip, _ := enroll.Parse(impTok)
	if err := impStore.CreateEnrollTokenAt(ctx, ip.Hash(), "isca", agentAddr, 0, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	tok, _ := enroll.New(fp)
	pt, _ := enroll.Parse(tok)
	statePath := filepath.Join(t.TempDir(), "agent.json")
	local, _ := agentcore.NewState(t.TempDir())
	core := agentcore.New(agentcore.Config{HostRoot: t.TempDir(), BackupDir: t.TempDir()}, local, quiet())
	go core.Run(ctx)
	agentCtx, stopAgent := context.WithCancel(ctx)
	go agentcore.Listen(agentCtx, quiet(), agentcore.ListenConfig{Addr: agentAddr, Token: tok, StatePath: statePath}, nil, core)

	time.Sleep(1500 * time.Millisecond) // o impostor tenta várias vezes
	if len(impSrv.Online()) != 0 || agentNamed(impStore, "isca") != nil {
		t.Fatal("o agente aceitou um Server com outro certificado")
	}
	if _, err := agentcore.LoadCredentials(statePath); err == nil {
		t.Fatal("o agente não deveria ter credencial antes do Server verdadeiro conectar")
	}
	stopImp()

	// 2) O Server verdadeiro tem o token com o endereço: conecta, matricula e o agente fica online
	if err := st.CreateEnrollTokenAt(ctx, pt.Hash(), "srv-inv", agentAddr, 0, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "matrícula", func() bool { return agentNamed(st, "srv-inv") != nil })
	// o Server registra a matrícula um instante antes de o agente gravar a credencial
	waitFor(t, "credencial do agente", func() bool { _, err := agentcore.LoadCredentials(statePath); return err == nil })
	a := agentNamed(st, "srv-inv")
	cr, err := agentcore.LoadCredentials(statePath)
	if err != nil || cr.AgentID != a.ID || cr.Server != "" {
		t.Fatalf("credencial gravada: %v %+v", err, cr)
	}

	// 3) O agente reinicia (sem token, só com a credencial gravada): o Server reconecta sozinho
	stopAgent()
	time.Sleep(300 * time.Millisecond)
	agentCtx2, stopAgent2 := context.WithCancel(ctx)
	defer stopAgent2()
	go agentcore.Listen(agentCtx2, quiet(), agentcore.ListenConfig{Addr: agentAddr, StatePath: statePath}, cr, core)
	waitFor(t, "reconexão", func() bool {
		g, _ := st.AgentByID(ctx, a.ID)
		return g.LastSeenAt != nil && time.Since(*g.LastSeenAt) < 3*time.Second && g.Address == agentAddr
	})
}

func TestDiscadorInformaPortaFechadaETempoEsgotado(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := store.New(testutil.DB(t))
	_, d, fp := startServer(t, ctx, st)
	closed := freeAddr(t) // ninguém escutando
	tok, _ := enroll.New(fp)
	pt, _ := enroll.Parse(tok)
	if err := st.CreateEnrollTokenAt(ctx, pt.Hash(), "srv-fechado", closed, 0, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "estado de erro", func() bool { return d.Links()[closed].State == "error" })
	if l := d.Links()[closed]; !strings.Contains(l.Error, "recusada") || l.NextTry.IsZero() {
		t.Fatalf("mensagem: %+v", l)
	}
	// o token excluído some da lista de conexões
	_ = st.DeleteToken(ctx, 1)
	ts, _ := st.ListPendingTokens(ctx)
	for _, x := range ts {
		_ = st.DeleteToken(ctx, x.ID)
	}
	waitFor(t, "endereço removido", func() bool { _, ok := d.Links()[closed]; return !ok })
}

// Agente local do Server: ele lê o token do arquivo entregue pelo Server. Se o Server reinicia antes da matrícula, grava
// um token novo ali e o antigo deixa de valer; o agente precisa usar o novo sem ser reiniciado.
func TestAgenteLocalUsaTokenRenovadoPeloServer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := store.New(testutil.DB(t))
	_, _, fp := startServer(t, ctx, st)
	agentAddr := freeAddr(t)

	// token A: o que o agente leu na subida (o Server reiniciou e ele não vale mais: não está no banco)
	velho, _ := enroll.New(fp)
	tokFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokFile, []byte(velho+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "agent.json")
	local, _ := agentcore.NewState(t.TempDir())
	core := agentcore.New(agentcore.Config{HostRoot: t.TempDir(), BackupDir: t.TempDir()}, local, quiet())
	go core.Run(ctx)
	go agentcore.Listen(ctx, quiet(), agentcore.ListenConfig{Addr: agentAddr, Token: velho, TokenFile: tokFile, StatePath: statePath}, nil, core)

	// token B: o Server (de novo no ar) gera outro, grava no arquivo e disca o agente
	novo, _ := enroll.New(fp)
	pn, _ := enroll.Parse(novo)
	if err := os.WriteFile(tokFile, []byte(novo+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateEnrollTokenAt(ctx, pn.Hash(), "coruja-server", agentAddr, 0, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "matrícula com o token novo", func() bool { return agentNamed(st, "coruja-server") != nil })
	waitFor(t, "credencial do agente", func() bool { _, err := agentcore.LoadCredentials(statePath); return err == nil })
}

// blackhole é um "cabo" TCP entre o Server e o agente que pode parar de repassar os dados sem fechar as conexões: é o que
// uma queda de rede (ou um firewall que esquece as conexões) faz. As conexões abertas depois do conserto passam normalmente.
type blackhole struct {
	l    net.Listener
	mu   sync.Mutex
	gen  int // conexões de uma geração anterior ficam mudas para sempre
	cuts int
}

func newBlackhole(t *testing.T, target string) *blackhole {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &blackhole{l: l}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			u, err := net.Dial("tcp", target)
			if err != nil {
				c.Close()
				continue
			}
			b.mu.Lock()
			gen := b.gen
			b.mu.Unlock()
			pipe := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if err != nil {
						dst.Close()
						return
					}
					b.mu.Lock()
					dead := b.cuts > gen
					b.mu.Unlock()
					if dead { // engole os dados e não fecha nada
						continue
					}
					if _, err := dst.Write(buf[:n]); err != nil {
						return
					}
				}
			}
			go pipe(u, c)
			go pipe(c, u)
		}
	}()
	return b
}

// cut deixa mudas as conexões abertas até agora; as próximas funcionam (a rede "voltou").
func (b *blackhole) cut() {
	b.mu.Lock()
	b.cuts++
	b.gen = b.cuts
	b.mu.Unlock()
}

// Depois de uma queda de rede que deixa as conexões mortas sem fechar, o Server encerra o canal por falta de sinal e
// precisa discar de novo: antes, a conexão morta seguia "aberta" e o agente ficava offline até o TCP desistir.
func TestReconectaDepoisDeQuedaDeRedeSemFechamento(t *testing.T) {
	defer agentsrv.SetIdleTimeoutForTest(agentsrv.SetIdleTimeoutForTest(2 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := store.New(testutil.DB(t))
	srv, _, fp := startServer(t, ctx, st)
	agentAddr := freeAddr(t)
	hole := newBlackhole(t, agentAddr)
	tok, _ := enroll.New(fp)
	pt, _ := enroll.Parse(tok)
	if err := st.CreateEnrollTokenAt(ctx, pt.Hash(), "srv-queda", hole.l.Addr().String(), 0, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	local, _ := agentcore.NewState(t.TempDir())
	core := agentcore.New(agentcore.Config{HostRoot: t.TempDir(), BackupDir: t.TempDir()}, local, quiet())
	go core.Run(ctx)
	go agentcore.Listen(ctx, quiet(), agentcore.ListenConfig{Addr: agentAddr, Token: tok, StatePath: filepath.Join(t.TempDir(), "agent.json")}, nil, core)
	var id int64
	waitFor(t, "agente online", func() bool {
		if a := agentNamed(st, "srv-queda"); a != nil {
			id = a.ID
			_, ok := srv.Online()[id]
			return ok
		}
		return false
	})
	first := srv.Online()[id]

	hole.cut()
	waitFor(t, "canal encerrado por falta de sinal", func() bool { _, ok := srv.Online()[id]; return !ok })
	waitFor(t, "reconexão depois da queda", func() bool { since, ok := srv.Online()[id]; return ok && since.After(first) })
}
