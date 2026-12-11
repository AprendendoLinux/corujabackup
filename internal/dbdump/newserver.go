package dbdump

// Servidor de banco novo (0.0.65): na restauração em outro servidor, quando lá não há banco do mesmo tipo mas há Docker, o
// agente cria um contêiner PERMANENTE (com volume de dados, reinício automático e, se pedido, porta publicada) e restaura
// os bancos nele. Diferente do teste de restauração, nada é apagado no fim: o contêiner passa a ser do administrador.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/dockerapi"
)

// NewServerOptions descreve o servidor de banco a criar.
type NewServerOptions struct {
	Engine   string // o do backup
	Version  string // a do servidor de origem (escolhe a imagem quando Image é vazio)
	Image    string
	Name     string // nome do contêiner (o volume de dados é <nome>-dados)
	Port     int    // porta publicada no servidor (0 = não publica: só outros contêineres alcançam)
	Password string // senha do administrador (root / postgres)
}

var containerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{1,62}$`)

// ValidContainerName diz se o nome serve para um contêiner novo.
func ValidContainerName(s string) bool { return containerNameRE.MatchString(s) }

// dataDir é onde a imagem oficial guarda os dados (o volume é montado aí).
func dataDir(engine, image string) string {
	switch engine {
	case EngineMySQL, EngineMariaDB:
		return "/var/lib/mysql"
	case EnginePostgres:
		// a partir da 18, a imagem oficial guarda em /var/lib/postgresql/<versão>/docker e declara o volume na pasta-mãe
		if m := regexp.MustCompile(`:(\d+)`).FindStringSubmatch(image); m != nil {
			if n, _ := strconv.Atoi(m[1]); n >= 18 {
				return "/var/lib/postgresql"
			}
		}
		return "/var/lib/postgresql/data"
	default:
		return "/data/db"
	}
}

func defaultPort(engine string) string {
	switch engine {
	case EngineMySQL, EngineMariaDB:
		return "3306/tcp"
	case EnginePostgres:
		return "5432/tcp"
	default:
		return "27017/tcp"
	}
}

// NewServer cria e inicia o contêiner e espera o banco aceitar conexões. Devolve a configuração para restaurar nele.
func NewServer(ctx context.Context, dk *dockerapi.Client, o NewServerOptions, h Hooks) (Config, error) {
	if dk == nil || !dk.Available(ctx) {
		return Config{}, errors.New("o Docker não está acessível neste agente: não há como criar um servidor de banco novo (restaure só os arquivos do dump)")
	}
	if !ValidContainerName(o.Name) {
		return Config{}, fmt.Errorf("nome de contêiner inválido: %q (letras, números, ponto, hífen e sublinhado)", o.Name)
	}
	if len(o.Password) < 12 {
		return Config{}, errors.New("a senha do administrador do banco precisa de pelo menos 12 caracteres")
	}
	if o.Port < 0 || o.Port > 65535 {
		return Config{}, errors.New("porta inválida")
	}
	if _, err := dk.Inspect(ctx, o.Name); err == nil {
		return Config{}, fmt.Errorf("já existe um contêiner chamado %s neste servidor: escolha outro nome", o.Name)
	}
	image := o.Image
	if image == "" {
		image = DefaultImage(o.Engine, o.Version)
	}
	cfg := Config{Engine: o.Engine, Mode: ModeDocker, Container: o.Name, Password: o.Password}
	var env []string
	switch o.Engine {
	case EngineMySQL:
		env, cfg.User = []string{"MYSQL_ROOT_PASSWORD=" + o.Password}, "root"
	case EngineMariaDB:
		env, cfg.User = []string{"MARIADB_ROOT_PASSWORD=" + o.Password, "MYSQL_ROOT_PASSWORD=" + o.Password}, "root"
	case EnginePostgres:
		env, cfg.User = []string{"POSTGRES_PASSWORD=" + o.Password}, "postgres"
	case EngineMongo:
		env, cfg.User, cfg.AuthDB = []string{"MONGO_INITDB_ROOT_USERNAME=root", "MONGO_INITDB_ROOT_PASSWORD=" + o.Password}, "root", "admin"
	default:
		return Config{}, fmt.Errorf("motor desconhecido: %q", o.Engine)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	h.log("info", "criando o servidor de banco novo: contêiner %s (%s)", o.Name, image)
	// andamento (0.0.69): os bytes da imagem baixados e descompactados; depois, a espera até o banco aceitar conexões
	if err := dk.PullProgress(ctx, image, func(done, total int64) {
		h.progress(PhaseCreate, "baixando a imagem "+image, "bytes", done, total)
	}); err != nil {
		return Config{}, fmt.Errorf("não foi possível obter a imagem %s: %w", image, err)
	}
	opts := dockerapi.CreateOptions{Image: image, Env: env, Name: o.Name, Network: "bridge", Restart: "unless-stopped",
		Binds:  []string{o.Name + "-dados:" + dataDir(o.Engine, image)},
		Labels: map[string]string{"coruja.restored": "1", "coruja.engine": o.Engine}}
	if o.Port > 0 {
		opts.Ports = map[string]int{defaultPort(o.Engine): o.Port}
	}
	id, err := dk.Create(ctx, opts)
	if err != nil {
		return Config{}, fmt.Errorf("não foi possível criar o contêiner %s: %w", o.Name, err)
	}
	if err := dk.Start(ctx, id); err != nil {
		// não inicia (ex.: a porta já está em uso): o contêiner recém-criado sai, para não ficar um pela metade
		cctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		_ = dk.Remove(cctx, id)
		if strings.Contains(err.Error(), "port is already allocated") || strings.Contains(err.Error(), "address already in use") {
			return Config{}, fmt.Errorf("a porta %d já está em uso neste servidor: escolha outra", o.Port)
		}
		return Config{}, fmt.Errorf("não foi possível iniciar o contêiner %s: %w", o.Name, err)
	}
	h.progress(PhaseCreate, "iniciando o banco no contêiner "+o.Name, "seconds", 0, int64(readyWait/time.Second))
	if err := waitReadyTick(ctx, DockerRunner{C: dk, Container: o.Name}, cfg, func(waited time.Duration) {
		h.progress(PhaseCreate, "iniciando o banco no contêiner "+o.Name, "seconds", int64(waited/time.Second), int64(readyWait/time.Second))
	}); err != nil {
		return Config{}, fmt.Errorf("o contêiner %s foi criado, mas o banco não ficou pronto: %w", o.Name, err)
	}
	where := "sem porta publicada (alcançável só por outros contêineres)"
	if o.Port > 0 {
		where = fmt.Sprintf("porta %d do servidor", o.Port)
	}
	h.log("info", "servidor de banco novo pronto: contêiner %s, volume %s-dados, %s, usuário %s", o.Name, o.Name, where, cfg.User)
	return cfg, nil
}

// CreateDefinerAccounts cria, num servidor de banco NOVO, as contas usadas como DEFINER no dump (MySQL/MariaDB), para as
// views, triggers e rotinas funcionarem como na origem. Cada conta recebe uma senha aleatória (redefina-a para usar).
func CreateDefinerAccounts(ctx context.Context, r Runner, c Config, dumpPath string) (int, error) {
	if c.Engine != EngineMySQL && c.Engine != EngineMariaDB {
		return 0, nil
	}
	return createDefiners(ctx, r, c, dumpPath)
}

// ServerVersion devolve a versão do servidor de banco ("desconhecida" se não der para saber).
func ServerVersion(ctx context.Context, r Runner, c Config) string {
	return newEngine(c.Engine).version(ctx, r, c)
}

// CompatNote compara a versão do backup com a do servidor que vai recebê-lo e devolve um aviso quando o destino é mais
// antigo (ex.: um dump do MySQL 9.0 num 5.7 costuma falhar por causa de collations novas), ou "" se não há o que avisar.
func CompatNote(engine, from, to string) string {
	a, b := verRE.FindStringSubmatch(from), verRE.FindStringSubmatch(to)
	if a == nil || b == nil {
		return ""
	}
	am, _ := strconv.Atoi(a[1])
	an, _ := strconv.Atoi(a[2])
	bm, _ := strconv.Atoi(b[1])
	bn, _ := strconv.Atoi(b[2])
	if bm > am || (bm == am && bn >= an) || (engine == EnginePostgres && bm == am) {
		return ""
	}
	return fmt.Sprintf("o backup é de um servidor %s e o destino é %s, mais antigo: a restauração pode falhar (recursos ou collations que a versão antiga não conhece)", a[0], b[0])
}
