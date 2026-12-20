// Coruja Backup · Server: orquestra agentes, agendamentos e nuvem; serve a interface web e o canal dos agentes.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/adminops"
	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/cloudmgr"
	"github.com/AprendendoLinux/corujabackup/internal/config"
	"github.com/AprendendoLinux/corujabackup/internal/db"
	"github.com/AprendendoLinux/corujabackup/internal/httpapi"
	"github.com/AprendendoLinux/corujabackup/internal/localagent"
	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/secrets"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/tlsutil"
	"github.com/AprendendoLinux/corujabackup/internal/version"
	"github.com/AprendendoLinux/corujabackup/internal/webui"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "theme" {
		os.Exit(themeCmd(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "admin" {
		os.Exit(adminCmd(os.Args[2:]))
	}
	showVersion := flag.Bool("version", false, "mostra a versão e sai")
	healthcheck := flag.Bool("healthcheck", false, "consulta /api/health local (usado no HEALTHCHECK do Docker)")
	flag.Parse()
	if *showVersion {
		fmt.Printf("%s Server %s\n", version.Name, version.Version)
		return
	}
	cfg, err := config.Load(config.Getenv)
	if *healthcheck {
		os.Exit(probe(cfg.Listen))
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(log)
	if err != nil {
		log.Error("configuração inválida", "erro", err.Error())
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("iniciando", "versão", version.Version, "banco", cfg.Redacted())

	cert, err := tlsutil.LoadOrCreate(cfg.DataDir + "/tls")
	if err != nil {
		log.Error("não foi possível preparar o certificado TLS (o volume /data é gravável?)", "erro", err.Error())
		os.Exit(1)
	}
	fp := tlsutil.Fingerprint(cert)
	log.Info("certificado do canal dos agentes pronto", "impressão_digital", fp[:32])

	d, err := db.Open(ctx, cfg.DSN(), 90*time.Second)
	if err != nil {
		log.Error("sem banco de dados", "erro", err.Error())
		os.Exit(1)
	}
	defer d.Close()
	applied, err := db.Migrate(ctx, d)
	if err != nil {
		log.Error("falha nas migrações", "erro", err.Error())
		os.Exit(1)
	}
	log.Info("banco pronto", "migrações_aplicadas", applied)

	box, err := secrets.Open(cfg.DataDir + "/secrets")
	if err != nil {
		log.Error("não foi possível preparar a chave de criptografia (o volume /data é gravável?)", "erro", err.Error())
		os.Exit(1)
	}
	st := store.New(d)
	if err := box.Verify(st.SealedSamples(ctx)); err != nil {
		log.Error("ATENÇÃO: "+err.Error()+". Restaure o secret.key do backup, ou reconecte as nuvens e recadastre senhas de canais/bancos", "arquivo", cfg.DataDir+"/secrets/secret.key")
	}
	// endereço de retorno do login das nuvens por popup: configuração da página Sistema (nasce com o do projeto, migração 018)
	if m, err := st.GetSettings(ctx, "oauth.broker_url"); err == nil {
		cloud.SetBrokerURL(m["oauth.broker_url"])
	}
	clouds := cloudmgr.New(st, box)
	// 0.0.39: storages de rede antigos (um por compartilhamento) viram equipamento + acessos; o caminho de cada job não muda
	if n, g, err := clouds.ConvertLegacyDestinations(ctx); err != nil {
		log.Error("não foi possível converter os storages de rede para o formato novo (os antigos continuam funcionando)", "erro", err.Error())
	} else if n > 0 {
		log.Info("storages de rede convertidos para equipamento + acessos", "storages", n, "equipamentos", g)
	}
	// 0.0.55: a pasta dos storages SFTP da 0.0.54 (no equipamento) passa para os acessos; o caminho dos jobs não muda
	if n, err := clouds.MoveSFTPFolders(ctx); err != nil {
		log.Error("não foi possível passar a pasta dos storages SFTP para os acessos (continuam funcionando como estão)", "erro", err.Error())
	} else if n > 0 {
		log.Info("pasta dos storages SFTP passada para os acessos", "storages", n)
	}
	hub := agentsrv.New(st, version.Version)
	hub.Cloud = clouds
	hub.Box = box
	notifier := notify.New(st, box)
	// 0.0.83: o SMTP e o bot de antes viram os remetentes padrão (vários remetentes); o padrão fica espelhado em settings
	if n, err := notify.EnsureSenders(ctx, st, box); err != nil {
		log.Error("não foi possível preparar os remetentes (o SMTP e o bot atuais continuam funcionando)", "erro", err.Error())
	} else if n > 0 {
		log.Info("remetentes de notificação preparados", "remetentes", n)
	}
	// 0.0.43: canais antigos (cada um com o próprio SMTP ou token) passam a usar os remetentes centrais
	if n, err := notify.ConvertLegacyChannels(ctx, st, box); err != nil {
		log.Error("não foi possível converter os canais de notificação para os remetentes centrais (os antigos continuam funcionando)", "erro", err.Error())
	} else if n > 0 {
		log.Info("canais de notificação convertidos para os remetentes centrais", "canais", n)
	}
	// 0.0.52: listas de e-mail e de Telegram viram destinatários (e-mail e/ou Telegram juntos); o bot fica só com o token
	if n, err := notify.ConvertToContacts(ctx, st, box); err != nil {
		log.Error("não foi possível converter as listas em destinatários (as antigas continuam funcionando)", "erro", err.Error())
	} else if n > 0 {
		log.Info("listas de notificação convertidas em destinatários", "destinatários", n)
	}
	if n, err := notify.ConvertLegacyRules(ctx, st); err != nil {
		log.Error("não foi possível converter as regras de notificação para a estratégia (as antigas continuam valendo)", "erro", err.Error())
	} else if n > 0 {
		log.Info("regras de notificação convertidas para a estratégia", "regras", n)
	}
	// 0.0.85: aviso de cada job só nos jobs; offline e resumos pelos responsáveis de cada agente e roteador
	if j, o, err := notify.ConvertResponsaveis(ctx, st, time.Now()); err != nil {
		log.Error("não foi possível passar os avisos para os jobs e os responsáveis", "erro", err.Error())
	} else if j+o > 0 {
		log.Info("avisos passados para os jobs e os responsáveis", "jobs", j, "responsáveis", o)
	}
	hub.Notify = notifier
	dialer := agentsrv.NewDialer(st.DialTargets) // o Server conecta em cada agente cadastrado (host:porta)
	hub.Dialer = dialer
	api := &httpapi.Server{DB: d, Store: st, Pinger: d, Agents: hub, Clouds: clouds, Box: box, Notifier: notifier, Started: time.Now(), Web: webui.Handler(),
		Fingerprint: fp, TrustProxy: cfg.TrustProxy}
	// primeira subida: administrador padrão admin/admin, obrigado a trocar a senha no primeiro login
	if created, err := adminops.EnsureDefaultAdmin(ctx, st); err != nil {
		log.Error("não foi possível criar o administrador padrão", "erro", err.Error())
	} else if created {
		log.Warn("PRIMEIRA SUBIDA: entre com o usuário admin e a senha admin; o sistema pede uma senha nova antes de liberar o uso")
	}
	// agente local: o Server já nasce com um agente que faz backup da própria máquina
	la := localagent.Config{Address: cfg.LocalAgent, Name: cfg.LocalAgentName, TokenFile: cfg.LocalAgentTokenFile}
	if created, err := localagent.Ensure(ctx, st, fp, la); err != nil {
		log.Error("não foi possível preparar a matrícula do agente local", "erro", err.Error())
	} else if created {
		log.Info("matrícula do agente local preparada: ele se conecta sozinho", "agente", la.Name, "endereço", la.Address)
		go localagent.Watch(ctx, st, la, log)
	}
	if n, err := st.CountUsers(ctx); err == nil && n == 0 { // sem o padrão (falhou): configuração inicial pela interface
		code, _ := auth.RandomToken(9)
		api.SetupCode = code
		log.Warn("CONFIGURAÇÃO INICIAL PENDENTE: abra a interface e informe este código para criar o administrador", "código", code)
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: api.Routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}

	errc := make(chan error, 2)
	go dialer.Run(ctx)
	go func() {
		if err := hub.Serve(ctx, dialer, cert); err != nil && ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
			errc <- err
		}
	}()
	go func() {
		log.Info("interface web/API", "endereço", cfg.Listen, "https", cfg.TLSCert != "")
		var err error
		if cfg.TLSCert != "" {
			err = srv.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
		} else {
			err = srv.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	go hub.WatchMissed(ctx)
	go notifier.Run(ctx)
	go api.TrackSpace(ctx) // espaço dos storages de rede (0.0.63)
	go func() {            // limpeza periódica de sessões e histórico antigo
		purge := func() {
			_ = st.PurgeSessions(ctx)
			_ = st.PurgeRuns(ctx, time.Now().AddDate(0, 0, -400))
			_ = st.PurgeNotifications(ctx, time.Now().AddDate(0, 0, -90))
		}
		purge()
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				purge()
			case <-ctx.Done():
				return
			}
		}
	}()
	log.Info("canal dos agentes (gRPC/TLS): o Server conecta nos agentes cadastrados")

	select {
	case err := <-errc:
		log.Error("servidor encerrou", "erro", err.Error())
		os.Exit(1)
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	log.Info("encerrado")
}

func probe(listen string) int {
	addr := listen
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	scheme := "http"
	c := http.Client{Timeout: 3 * time.Second}
	if os.Getenv("CORUJA_TLS_CERT") != "" {
		scheme = "https"
		c.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // só consulta o próprio processo (127.0.0.1)
	}
	resp, err := c.Get(scheme + "://" + addr + "/api/health")
	if err != nil || resp.StatusCode != 200 {
		return 1
	}
	return 0
}
