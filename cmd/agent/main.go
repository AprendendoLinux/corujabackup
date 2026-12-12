// Coruja Backup · Agente: leve, roda no servidor de destino e fala só com o Server (IP:porta + token).
// Matrícula com o token (uma vez), canal permanente gRPC/TLS com batimentos e reconexão automática e, desde a Fase 2,
// execução dos jobs de arquivos (tar.gz) com agenda própria e fila local de resultados.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/dockerapi"
	"github.com/AprendendoLinux/corujabackup/internal/version"
)

func main() {
	// pacote .deb/.rpm: /etc/coruja-agent/coruja-agent.conf (token, porta e opções); antes dos flags, que leem o ambiente
	cfgFile := configPath()
	if cfgFile != "" {
		vals, err := readConfig(cfgFile)
		if err == nil {
			err = applyConfig(cfgFile, vals, slog.New(slog.NewTextHandler(os.Stdout, nil)))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "arquivo de configuração inválido:", err)
			os.Exit(2)
		}
	}
	listen := flag.String("listen", envOr("CORUJA_LISTEN", ":23847"), "porta onde o agente espera a conexão do Server")
	token := flag.String("token", os.Getenv("CORUJA_TOKEN"), "token de matrícula (gerado na interface web; uso único; um token novo matricula o agente de novo)")
	tokenFile := flag.String("token-file", os.Getenv("CORUJA_TOKEN_FILE"), "arquivo de onde ler o token de matrícula (agente local do Server: ele grava o token ali)")
	dataDir := flag.String("data", envOr("CORUJA_DATA_DIR", "/var/lib/coruja-agent"), "pasta onde o agente guarda a própria credencial e a fila local")
	hostRoot := flag.String("host-root", envOr("CORUJA_HOST_ROOT", "/"), "raiz da máquina vista pelo agente (use /host se montar a máquina nesse caminho)")
	backupDir := flag.String("backup-dir", envOr("CORUJA_BACKUP_DIR", "/backups"), "pasta onde os arquivos de backup são gravados")
	hostWrite := flag.String("host-write", os.Getenv("CORUJA_HOST_WRITE"), "raiz gravável da máquina, só para a pasta de backup local escolhida na interface (padrão: /host-rw no contêiner)")
	showVersion := flag.Bool("version", false, "mostra a versão e sai")
	flag.Parse()
	if *showVersion {
		fmt.Printf("%s Agente %s\n", version.Name, version.Version)
		return
	}
	// "coruja-agent ocupado" (0.0.72): sai com 75 se o agente em execução tem backup ou restauração em andamento. Usado
	// pelo pacote .deb/.rpm (não reinicia no meio) e pelo Watchtower (pré-atualização: não atualiza agora).
	if flag.Arg(0) == "ocupado" {
		if agentcore.IsBusy(*dataDir) {
			fmt.Println("ocupado: há backup ou restauração em andamento")
			os.Exit(agentcore.ExitBusy)
		}
		fmt.Println("livre")
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if os.Getenv("CORUJA_SERVER") != "" {
		log.Warn("CORUJA_SERVER é ignorada: desde a versão 0.0.17 é o Server que conecta no agente (pode remover da stack)")
	}

	// No contêiner, o acesso ao Docker é obrigatório (a stack sempre monta o socket). Instalado direto na máquina (pacote
	// .deb/.rpm, 0.0.36), é opcional: sem ele, só os bancos em contêiner e o teste de restauração real ficam de fora.
	if err := checkDocker(os.Getenv("CORUJA_DOCKER_SOCKET")); err != nil {
		if inContainer() {
			log.Error(err.Error())
			os.Exit(2)
		}
		log.Info("Docker não encontrado nesta máquina: bancos em contêiner e o teste de restauração real ficam indisponíveis; bancos pela rede usam os clientes instalados aqui (mysqldump, pg_dump, mongodump)")
	}

	// de onde reler o token até a matrícula: o arquivo entregue pelo Server (agente local) ou o de configuração (pacote)
	var readTok func() string
	tokWhere := ""
	switch {
	case *tokenFile != "":
		readTok, tokWhere = func() string { return agentcore.ReadTokenFile(*tokenFile) }, *tokenFile
	case cfgFile != "":
		readTok, tokWhere = func() string { return configToken(cfgFile) }, cfgFile
	}
	stPath := filepath.Join(*dataDir, "agent.json")
	st, err := agentcore.LoadCredentials(stPath)
	if err != nil {
		st = nil
		if strings.TrimSpace(*token) == "" && readTok != nil {
			*token = waitToken(ctx, log, tokWhere, readTok)
		}
		if strings.TrimSpace(*token) == "" {
			log.Error("agente ainda não matriculado: informe o token gerado na interface (CORUJA_TOKEN, ou TOKEN em " + DefaultConfig + ")")
			os.Exit(2)
		}
	}
	local, err := agentcore.NewState(*dataDir)
	if err != nil {
		log.Error("não foi possível preparar a pasta de dados do agente", "erro", err.Error())
		os.Exit(1)
	}
	if *hostWrite == "" { // fora de contêiner o agente enxerga o próprio "/"; no contêiner, a montagem separada
		if *hostRoot == "/" {
			*hostWrite = "/"
		} else {
			*hostWrite = "/host-rw"
		}
	}
	core := agentcore.New(agentcore.Config{HostRoot: *hostRoot, HostWriteRoot: *hostWrite, BackupRoots: splitList(os.Getenv("CORUJA_BACKUP_ROOTS")), BackupDir: *backupDir,
		AllowedPaths: splitList(os.Getenv("CORUJA_ALLOWED_PATHS")), AllowedContainers: splitList(os.Getenv("CORUJA_ALLOWED_CONTAINERS")), DestDir: envOr("CORUJA_DEST_DIR", "/destinos")}, local, log)
	if err := os.MkdirAll(*backupDir, 0o750); err != nil {
		log.Warn("a pasta de backups não está disponível (monte um volume gravável)", "pasta", *backupDir, "erro", err.Error())
	}
	id := int64(0)
	if st != nil {
		id = st.AgentID
	}
	log.Info("agente iniciado", "versão", version.Version, "agente", id, "origem_do_host", *hostRoot, "pasta_de_backups", *backupDir)
	go core.Run(ctx)
	// pacote atualizado com o agente ocupado: ele sai quando ficar livre e o systemd sobe a versão nova (0.0.72)
	exe := ""
	if !inContainer() {
		if p, err := os.Executable(); err == nil {
			exe = p
		}
	}
	go core.WatchUpgrade(ctx, *dataDir, exe, 15*time.Second, stop)
	if err := agentcore.Listen(ctx, log, agentcore.ListenConfig{Addr: *listen, Token: strings.TrimSpace(*token), TokenRead: readTok, TokenWhere: tokWhere, StatePath: stPath}, st, core); err != nil {
		log.Error("o agente não pôde iniciar", "erro", err.Error())
		os.Exit(1)
	}
	log.Info("agente encerrado")
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// inContainer diz se o agente roda num contêiner (a imagem oficial define CORUJA_CONTAINER=1; o Docker cria /.dockerenv).
func inContainer() bool {
	if os.Getenv("CORUJA_CONTAINER") != "" {
		return true
	}
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// checkDocker exige o socket do Docker montado no agente (- /var/run/docker.sock:/var/run/docker.sock).
func checkDocker(sock string) error {
	if sock == "" {
		sock = dockerapi.DefaultSocket
	}
	st, err := os.Stat(sock)
	if err != nil || st.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("o agente precisa de acesso ao Docker: monte o socket na stack (volumes: - /var/run/docker.sock:/var/run/docker.sock) e suba de novo (procurado em %s)", sock)
	}
	return nil
}
