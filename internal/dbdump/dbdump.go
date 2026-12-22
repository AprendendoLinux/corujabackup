package dbdump

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/dockerapi"
)

const (
	EngineMySQL    = "mysql"
	EngineMariaDB  = "mariadb"
	EnginePostgres = "postgres"
	EngineMongo    = "mongodb"

	ModeDocker  = "docker"
	ModeNetwork = "network"

	RestoreNone       = "none"
	RestoreStructural = "structural"
	RestoreFull       = "full"
)

// Config é a configuração de um job de banco de dados (vem do Server).
type Config struct {
	Engine        string
	Mode          string
	Container     string
	Host          string
	Port          int
	User          string
	Password      string
	AuthDB        string
	Databases     []string // vazio = todos (menos Exclude)
	Exclude       []string
	SSLSkipVerify bool
	RestoreTest   string
	RestoreImage  string
}

type Hooks struct {
	Logf func(level, format string, args ...any)
	// Progress, se informado, recebe o andamento (0.0.60): a fase (PhaseDump ou PhaseRestoreTest), o detalhe (o banco
	// em curso), a unidade ("bytes" ou "items"), quanto já foi e o total.
	Progress func(phase, detail, unit string, done, total int64)
}

// Fases informadas em Hooks.Progress.
const (
	PhaseDump        = "dumping"
	PhaseRestoreTest = "restore_test"
	PhaseRestore     = "restoring_db" // restauração de um banco (0.0.65): bytes do dump entregues ao servidor
	PhaseCreate      = "creating_db"  // servidor de banco novo (0.0.69): a imagem baixada e a espera até aceitar conexões
)

func (h Hooks) log(level, f string, a ...any) {
	if h.Logf != nil {
		h.Logf(level, f, a...)
	}
}

func (h Hooks) progress(phase, detail, unit string, done, total int64) {
	if h.Progress != nil {
		h.Progress(phase, detail, unit, done, total)
	}
}

// FailedDB é um banco que não pôde ser salvo (os outros seguem: 0.0.60).
type FailedDB struct {
	DB  string `json:"database"`
	Err string `json:"error"`
}

var dbNameRE = regexp.MustCompile(`^[A-Za-z0-9_.$@-]{1,64}$`)

// ValidName impede nomes de banco que possam virar argumentos maliciosos.
func ValidName(n string) bool { return dbNameRE.MatchString(n) && !strings.HasPrefix(n, "-") }

func (c Config) validate() error {
	switch c.Engine {
	case EngineMySQL, EngineMariaDB, EnginePostgres, EngineMongo:
	case EngineSQLServer:
		if c.Mode != ModeLocal {
			return errors.New("o SQL Server é salvo só na própria máquina do agente (modo local)")
		}
		if _, ok := SQLServerInstance(c.Host); !ok {
			return fmt.Errorf("instância do SQL Server inválida: %q (informe o nome da instância desta máquina, como SQLEXPRESS, ou deixe vazio para a padrão)", c.Host)
		}
	default:
		return fmt.Errorf("motor de banco desconhecido: %q", c.Engine)
	}
	switch c.Mode {
	case ModeLocal:
		if c.Engine != EngineSQLServer {
			return errors.New("o modo local é só do SQL Server: para os outros bancos, use o modo rede")
		}
	case ModeDocker:
		if c.Container == "" {
			return errors.New("informe o contêiner do banco")
		}
	case ModeNetwork:
		if c.Host == "" {
			return errors.New("informe o endereço do banco")
		}
	default:
		return fmt.Errorf("modo inválido: %q", c.Mode)
	}
	for _, d := range c.Databases {
		if !ValidName(d) {
			return fmt.Errorf("nome de banco inválido: %q", d)
		}
	}
	return nil
}

// engine isola o que muda entre os SGBDs.
type engine interface {
	ext() string
	// list devolve todos os bancos do servidor.
	list(ctx context.Context, r Runner, c Config) ([]string, error)
	dump(ctx context.Context, r Runner, c Config, db string, w io.Writer) (warn string, err error)
	// check confere a estrutura do dump (sem restaurar): pg_restore --list, mongorestore --dryRun...
	check(ctx context.Context, r Runner, c Config, file string, db string) error
	// count conta tabelas/coleções do banco de origem (para comparar com o restaurado).
	count(ctx context.Context, r Runner, c Config, db string) (int64, error)
	version(ctx context.Context, r Runner, c Config) string
	defaultExclude() []string
}

func newEngine(name string) engine {
	switch name {
	case EngineMySQL, EngineMariaDB:
		return mysqlEngine{}
	case EnginePostgres:
		return pgEngine{}
	case EngineSQLServer:
		return newSQLServer()
	default:
		return mongoEngine{}
	}
}

// DumpFile é um arquivo gerado.
type DumpFile struct {
	Name   string `json:"name"`
	DB     string `json:"database,omitempty"`
	Path   string `json:"-"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Tables int64  `json:"tables"`
}

type Output struct {
	Dir      string
	Files    []DumpFile
	Version  string
	Warnings int
	Engine   string
	Notes    []string // linhas de resumo (ex.: resultado do teste de restauração)
	// Failed: os bancos que não puderam ser salvos. Os outros foram salvos normalmente; quem chama decide o estado final
	// (um backup parcial nunca é entregue como completo).
	Failed []FailedDB
	Total  int // bancos que deveriam ser salvos
}

type Manifest struct {
	Tool      string     `json:"tool"`
	CreatedAt time.Time  `json:"created_at"`
	Engine    string     `json:"engine"`
	Version   string     `json:"server_version"`
	Source    string     `json:"source"`
	Databases []DumpFile `json:"files"`
}

// ResolveRunner escolhe onde os comandos rodam e, no modo contêiner, completa as credenciais que faltarem usando o
// ambiente do próprio contêiner (MYSQL_ROOT_PASSWORD, POSTGRES_PASSWORD...).
func ResolveRunner(ctx context.Context, cfg *Config, dk *dockerapi.Client) (Runner, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Mode == ModeNetwork {
		return LocalRunner{}, nil
	}
	if cfg.Mode == ModeLocal {
		inst, _ := SQLServerInstance(cfg.Host)
		return sqlRunner{inst: inst}, nil
	}
	if dk == nil || !dk.Available(ctx) {
		return nil, errors.New("o Docker não está acessível neste agente: para bancos em contêiner, o agente precisa do Docker (no contêiner do agente, monte /var/run/docker.sock); sem Docker, use o modo rede")
	}
	ins, err := dk.Inspect(ctx, cfg.Container)
	if err != nil {
		return nil, fmt.Errorf("contêiner %q não encontrado: %w", cfg.Container, err)
	}
	if !ins.State.Running {
		return nil, fmt.Errorf("o contêiner %q não está em execução", cfg.Container)
	}
	env := ins.Env()
	if cfg.Password == "" {
		switch cfg.Engine {
		case EngineMySQL:
			cfg.User, cfg.Password = firstNonEmpty(cfg.User, "root"), env["MYSQL_ROOT_PASSWORD"]
		case EngineMariaDB:
			cfg.User, cfg.Password = firstNonEmpty(cfg.User, "root"), firstNonEmpty(env["MARIADB_ROOT_PASSWORD"], env["MYSQL_ROOT_PASSWORD"])
		case EnginePostgres:
			cfg.User, cfg.Password = firstNonEmpty(cfg.User, env["POSTGRES_USER"], "postgres"), env["POSTGRES_PASSWORD"]
		case EngineMongo:
			cfg.User, cfg.Password = firstNonEmpty(cfg.User, env["MONGO_INITDB_ROOT_USERNAME"]), env["MONGO_INITDB_ROOT_PASSWORD"]
		}
	}
	if cfg.User == "" {
		switch cfg.Engine {
		case EngineMySQL, EngineMariaDB:
			cfg.User = "root"
		case EnginePostgres:
			cfg.User = firstNonEmpty(env["POSTGRES_USER"], "postgres")
		}
	}
	if cfg.RestoreImage == "" {
		cfg.RestoreImage = ins.Config.Image
	}
	return DockerRunner{C: dk, Container: cfg.Container}, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// ListDatabases devolve os bancos que seriam salvos (usado pelo "testar conexão" da interface).
func ListDatabases(ctx context.Context, cfg Config, r Runner) ([]string, string, error) {
	e := newEngine(cfg.Engine)
	all, err := e.list(ctx, r, cfg)
	if err != nil {
		return nil, "", err
	}
	dbs := filterDBs(all, cfg, e)
	if pc, ok := e.(permChecker); ok {
		if err := pc.checkPerms(ctx, cfg, dbs, cfg.RestoreTest == RestoreFull); err != nil {
			return nil, "", err
		}
	}
	return dbs, e.version(ctx, r, cfg), nil
}

func filterDBs(all []string, cfg Config, e engine) []string {
	skip := map[string]bool{}
	for _, d := range append(e.defaultExclude(), cfg.Exclude...) {
		skip[d] = true
	}
	var out []string
	if len(cfg.Databases) > 0 {
		out = append(out, cfg.Databases...)
	} else {
		for _, d := range all {
			if ValidName(d) && !skip[d] {
				out = append(out, d)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Run faz o dump de todos os bancos selecionados para workdir e devolve o que foi gerado. Um banco que não pode ser
// salvo não impede os outros (0.0.60): ele vai para Output.Failed, com o motivo, e quem chama marca a execução como
// falha mesmo assim (um backup parcial nunca é entregue como completo). Run só falha sozinho quando nenhum banco foi salvo.
func Run(ctx context.Context, cfg Config, r Runner, dk *dockerapi.Client, workdir string, h Hooks) (*Output, error) {
	e := newEngine(cfg.Engine)
	if err := os.MkdirAll(workdir, 0o750); err != nil {
		return nil, err
	}
	h.log("info", "motor: %s · origem: %s", cfg.Engine, r.Where())
	all, err := e.list(ctx, r, cfg)
	listed := true
	if err != nil {
		if len(cfg.Databases) == 0 {
			return nil, fmt.Errorf("não foi possível listar os bancos (informe os bancos manualmente se o cliente de listagem não existir): %w", err)
		}
		// com a lista informada seguimos mesmo sem conseguir listar (ex.: MongoDB em modo rede, sem mongosh no agente)
		h.log("warn", "não foi possível listar os bancos do servidor (%v); usando a lista informada", err)
		listed = false
		all = cfg.Databases
	}
	dbs := filterDBs(all, cfg, e)
	if len(cfg.Databases) > 0 && listed {
		have := map[string]bool{}
		for _, d := range all {
			have[d] = true
		}
		for _, d := range cfg.Databases {
			if !have[d] {
				return nil, fmt.Errorf("o banco %q não existe no servidor", d)
			}
		}
	}
	if len(dbs) == 0 {
		return nil, errors.New("nenhum banco para salvar (todos foram excluídos ou o servidor está vazio)")
	}
	out := &Output{Dir: workdir, Engine: cfg.Engine, Version: e.version(ctx, r, cfg), Total: len(dbs)}
	h.log("info", "versão do servidor: %s · %d banco(s): %s", out.Version, len(dbs), strings.Join(dbs, ", "))

	// andamento: pelo tamanho de cada banco quando o servidor informa (um banco grande não trava a barra); senão, por banco
	unit, weights := "items", map[string]int64{}
	var total int64
	if sz, ok := e.(interface {
		sizes(ctx context.Context, r Runner, c Config) (map[string]int64, error)
	}); ok {
		if m, err := sz.sizes(ctx, r, cfg); err == nil && len(m) > 0 {
			unit, weights = "bytes", m
		}
	}
	for _, db := range dbs {
		if unit == "bytes" {
			weights[db] = max(weights[db], 1<<10) // banco vazio ainda conta um pouco
		} else {
			weights[db] = 1
		}
		total += weights[db]
	}
	var done int64
	for i, db := range dbs {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		detail := fmt.Sprintf("banco %s (%d de %d)", db, i+1, len(dbs))
		h.progress(PhaseDump, detail, unit, done, total)
		w := weights[db]
		on := func(n int64) {
			if unit == "bytes" {
				h.progress(PhaseDump, detail, unit, done+min(n, w), total)
			}
		}
		var f DumpFile
		var warn string
		var forced bool
		if fd, ok := e.(fileDumper); ok {
			f, warn, err = dumpToFile(ctx, fd, cfg, db, workdir, e.ext(), on, h)
		} else {
			f, warn, forced, err = dumpOne(ctx, e, cfg, r, db, workdir, on, h)
		}
		done += w
		if err == nil {
			if cerr := e.check(ctx, r, cfg, f.Path, db); cerr != nil {
				err = fmt.Errorf("o dump não passou na conferência estrutural: %w", cerr)
				os.Remove(f.Path)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out.Failed = append(out.Failed, FailedDB{DB: db, Err: err.Error()})
			h.log("error", "banco %s: NÃO FOI SALVO: %v", db, err)
			continue
		}
		if warn != "" {
			out.Warnings++
			h.log("warn", "banco %s: %s", db, warn)
		}
		var counted bool
		if forced {
			// salvo sem os objetos com erro: a conferência da restauração compara com o que está no arquivo, e não
			// com a origem (que ainda tem os objetos quebrados)
			if n, err := countDumpObjects(f.Path); err == nil {
				f.Tables, counted = n, true
			}
		}
		if !counted {
			if n, err := e.count(ctx, r, cfg, db); err == nil {
				f.Tables = n
			}
		}
		h.log("info", "banco %s: %s, %d tabela(s)/coleção(ões), conferido", db, humanBytes(f.Bytes), f.Tables)
		out.Files = append(out.Files, f)
	}
	h.progress(PhaseDump, "", unit, total, total)
	if len(out.Files) == 0 {
		if len(out.Failed) == 1 {
			return nil, fmt.Errorf("banco %s: %s", out.Failed[0].DB, out.Failed[0].Err)
		}
		return nil, fmt.Errorf("nenhum dos %d bancos pôde ser salvo (o primeiro erro: banco %s: %s)", len(dbs), out.Failed[0].DB, out.Failed[0].Err)
	}
	if g, ok := e.(interface {
		globals(ctx context.Context, r Runner, c Config, w io.Writer) error
	}); ok && len(cfg.Databases) == 0 {
		path := filepath.Join(workdir, "globals.sql")
		f, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		gerr := g.globals(ctx, r, cfg, f)
		f.Close()
		if gerr != nil {
			out.Warnings++
			h.log("warn", "não foi possível salvar papéis/globais: %v", gerr)
			os.Remove(path)
		} else if df, err := fileInfo(path, "globals.sql", ""); err == nil {
			out.Files = append(out.Files, df)
			h.log("info", "papéis e permissões globais salvos (%s)", humanBytes(df.Bytes))
		}
	}
	m := Manifest{Tool: "Coruja Backup", CreatedAt: time.Now().UTC(), Engine: cfg.Engine, Version: out.Version, Source: r.Where(), Databases: out.Files}
	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(workdir, "manifest.json"), mb, 0o640); err != nil {
		return nil, err
	}
	return out, nil
}

// forceDumper é um motor que sabe refazer o dump ignorando objetos com erro (MySQL/MariaDB: --force), para quando só
// algumas views ou rotinas estão quebradas na origem (ex.: uma view que aponta para um banco que não existe mais).
type forceDumper interface {
	retryForced(err error) bool
	dumpForced(ctx context.Context, r Runner, c Config, db string, w io.Writer) (warn string, err error)
}

func dumpOne(ctx context.Context, e engine, cfg Config, r Runner, db, dir string, on func(int64), h Hooks) (_ DumpFile, _ string, forced bool, _ error) {
	name := db + e.ext()
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return DumpFile{}, "", false, err
	}
	warn, derr := e.dump(ctx, r, cfg, db, &countWriter{w: f, on: on})
	if fd, ok := e.(forceDumper); ok && derr != nil && ctx.Err() == nil && fd.retryForced(derr) {
		// um objeto quebrado na origem (view, rotina) não deve custar o banco inteiro: refaz pulando só o que dá erro
		h.log("warn", "banco %s: %v", db, derr)
		h.log("warn", "banco %s: refazendo o dump pulando os objetos com erro (o resto do banco é salvo normalmente)", db)
		if _, err := f.Seek(0, io.SeekStart); err == nil && f.Truncate(0) == nil {
			warn, derr = fd.dumpForced(ctx, r, cfg, db, &countWriter{w: f, on: on})
			forced = true
		}
	}
	cerr := f.Close()
	if derr != nil {
		os.Remove(path)
		return DumpFile{}, "", false, derr
	}
	if cerr != nil {
		return DumpFile{}, "", false, cerr
	}
	df, err := fileInfo(path, name, db)
	if err != nil {
		return DumpFile{}, "", false, err
	}
	if df.Bytes == 0 {
		return DumpFile{}, "", false, errors.New("o dump saiu vazio")
	}
	return df, warn, forced, nil
}

// dumpToFile: o motor grava o backup direto no arquivo (SQL Server).
func dumpToFile(ctx context.Context, fd fileDumper, cfg Config, db, dir, ext string, on func(int64), h Hooks) (DumpFile, string, error) {
	name := db + ext
	path := filepath.Join(dir, name)
	warn, err := fd.dumpFile(ctx, cfg, db, path, on, h)
	if err != nil {
		os.Remove(path)
		return DumpFile{}, "", err
	}
	df, err := fileInfo(path, name, db)
	if err != nil {
		return DumpFile{}, "", err
	}
	if df.Bytes == 0 {
		return DumpFile{}, "", errors.New("o backup saiu vazio")
	}
	return df, warn, nil
}

// countWriter conta o que passa e informa o total escrito (andamento do dump).
type countWriter struct {
	w  io.Writer
	n  int64
	on func(int64)
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if c.on != nil && n > 0 {
		c.on(c.n)
	}
	return n, err
}

func fileInfo(path, name, db string) (DumpFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return DumpFile{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return DumpFile{}, err
	}
	return DumpFile{Name: name, DB: db, Path: path, Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

func humanBytes(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(u), 0
	for m := n / u; m >= u; m /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// dumpObjectRE: as tabelas e views criadas num dump do MySQL/MariaDB (a view aparece duas vezes: a estrutura
// provisória e a definitiva; por isso os nomes são contados sem repetir).
var dumpObjectRE = regexp.MustCompile("^(?:/\\*!\\d+ )?CREATE (?:TABLE|[^`]*VIEW) `((?:[^`]|``)+)`")

// countDumpObjects conta as tabelas e views que estão no arquivo de um dump do MySQL/MariaDB.
func countDumpObjects(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	// linha a linha, sem limite de tamanho: os INSERTs podem ser enormes, e só o começo de cada linha interessa
	seen := map[string]bool{}
	br := bufio.NewReaderSize(f, 64<<10)
	start := true
	for {
		chunk, err := br.ReadSlice('\n')
		if start {
			if m := dumpObjectRE.FindSubmatch(chunk); m != nil {
				seen[string(m[1])] = true
			}
		}
		start = err == nil // ErrBufferFull: o resto da linha vem no próximo pedaço
		if err == io.EOF {
			return int64(len(seen)), nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return 0, err
		}
	}
}
