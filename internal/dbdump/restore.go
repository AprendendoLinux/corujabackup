package dbdump

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/dockerapi"
)

var verRE = regexp.MustCompile(`^(\d+)\.(\d+)`)

// DefaultImage escolhe a imagem do servidor descartável a partir do motor e da versão do servidor de origem.
func DefaultImage(engine, version string) string {
	m := verRE.FindStringSubmatch(version)
	major, minor := "", ""
	if m != nil {
		major, minor = m[1], m[2]
	}
	switch engine {
	case EngineMySQL:
		if major != "" {
			return "mysql:" + major + "." + minor
		}
		return "mysql:8.4"
	case EngineMariaDB:
		if major != "" {
			return "mariadb:" + major + "." + minor
		}
		return "mariadb:11.4"
	case EnginePostgres:
		if major != "" {
			return "postgres:" + major
		}
		return "postgres:17"
	default:
		if major != "" {
			return "mongo:" + major + "." + minor
		}
		return "mongo:7.0"
	}
}

// RestoreTest restaura todos os dumps em um servidor descartável (contêiner sem rede, apagado ao final) e confere que
// o número de tabelas/coleções restauradas é igual ao da origem. É a prova de que o backup realmente se restaura.
func RestoreTest(ctx context.Context, dk *dockerapi.Client, cfg Config, out *Output, h Hooks) error {
	if dk == nil || !dk.Available(ctx) {
		return errors.New("o Docker não está acessível neste agente: o teste de restauração real precisa dele (sem Docker, use a conferência estrutural)")
	}
	image := cfg.RestoreImage
	if image == "" {
		image = DefaultImage(cfg.Engine, out.Version)
	}
	parent, budget := ctx, restoreBudget(out)
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	h.log("info", "teste de restauração: preparando servidor descartável (%s)", image)
	if err := dk.Pull(ctx, image); err != nil {
		return fmt.Errorf("não foi possível obter a imagem %s: %w", image, err)
	}
	pw := randHex(12)
	var env []string
	rc := Config{Engine: cfg.Engine, Mode: ModeDocker}
	switch cfg.Engine {
	case EngineMySQL:
		env, rc.User, rc.Password = []string{"MYSQL_ROOT_PASSWORD=" + pw}, "root", pw
	case EngineMariaDB:
		env, rc.User, rc.Password = []string{"MARIADB_ROOT_PASSWORD=" + pw, "MYSQL_ROOT_PASSWORD=" + pw}, "root", pw
	case EnginePostgres:
		env, rc.User, rc.Password = []string{"POSTGRES_PASSWORD=" + pw}, "postgres", pw
	}
	id, err := dk.Create(ctx, dockerapi.CreateOptions{Image: image, Env: env, Memory: 2 << 30, Labels: map[string]string{"coruja.restore-test": "1"}})
	if err != nil {
		return fmt.Errorf("não foi possível criar o servidor descartável: %w", err)
	}
	defer func() { // limpeza mesmo se o contexto já expirou
		cctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		_ = dk.Remove(cctx, id)
	}()
	if err := dk.Start(ctx, id); err != nil {
		return fmt.Errorf("não foi possível iniciar o servidor descartável: %w", err)
	}
	rc.Container = id
	r := DockerRunner{C: dk, Container: id}
	e := newEngine(cfg.Engine)
	if err := waitReady(ctx, r, rc); err != nil {
		return err
	}
	total := countDumps(out)
	h.log("info", "teste de restauração: servidor pronto; restaurando %d arquivo(s)", total)
	mysqlLike := cfg.Engine == EngineMySQL || cfg.Engine == EngineMariaDB
	var pending []DumpFile
	for _, f := range out.Files {
		if f.DB == "" {
			continue // globais (papéis) não entram no teste
		}
		if mysqlLike {
			n, err := createDefiners(ctx, r, rc, f.Path)
			if err != nil {
				h.log("warn", "teste de restauração: %s: não foi possível criar as contas usadas como DEFINER: %v", f.DB, err)
			} else if n > 0 {
				h.log("info", "teste de restauração: %s usa %d conta(s) como DEFINER (views, triggers ou rotinas); criadas só no servidor descartável", f.DB, n)
			}
		}
		pending = append(pending, f)
	}
	// Todos os bancos são testados, mesmo depois de uma falha (0.0.60). Um banco pode depender de outro (uma view que lê
	// a tabela de outro banco): se ele vier antes na ordem, falha; por isso quem falhou é tentado de novo depois dos outros,
	// enquanto houver progresso.
	try := func(f DumpFile, pass int) (int64, error) {
		if pass > 1 && mysqlLike {
			_, _ = mysqlEngine{}.query(ctx, r, rc, "DROP DATABASE IF EXISTS `"+f.DB+"`")
		}
		return restoreAndCount(ctx, r, rc, e, f)
	}
	restored, lastErr, untested, err := restoreAll(ctx, parent, pending, total, h, try)
	if err != nil {
		return err
	}
	h.progress(PhaseRestoreTest, "", "items", int64(restored), int64(total))
	if len(untested) > 0 {
		h.log("warn", "teste de restauração: o tempo do teste (%s, pelo tamanho de %s dos dumps) acabou com %d de %d banco(s) conferidos; não testados: %s",
			fmtMinutes(budget), humanBytes(dumpBytes(out)), restored, total, strings.Join(untested, ", "))
	}
	if len(lastErr) == 0 && len(untested) == 0 {
		return nil
	}
	if len(lastErr) == 0 {
		return fmt.Errorf("tempo do teste esgotado (%s): %d de %d banco(s) restauraram e conferem; não testados: %s",
			fmtMinutes(budget), restored, total, strings.Join(untested, ", "))
	}
	var names []string
	for db := range lastErr {
		names = append(names, db)
	}
	sort.Strings(names)
	var parts []string
	for _, db := range names {
		parts = append(parts, db+": "+lastErr[db].Error())
	}
	if len(untested) > 0 {
		parts = append(parts, "não testados (tempo esgotado): "+strings.Join(untested, ", "))
	}
	return fmt.Errorf("%d de %d banco(s) não passaram (os outros %d restauraram e conferem) | %s", total-restored, total, restored, strings.Join(parts, " | "))
}

// restoreAll restaura os bancos um a um, com nova tentativa para quem falhou (pode depender de outro banco), até acabar
// o tempo de ctx. Devolve quantos restauraram e conferem, o erro de cada um que não passou e os que ficaram sem teste
// porque o tempo acabou; err só quando parent foi cancelado (o job foi cancelado).
func restoreAll(ctx, parent context.Context, pending []DumpFile, total int, h Hooks, try func(f DumpFile, pass int) (int64, error)) (restored int, lastErr map[string]error, untested []string, err error) {
	lastErr = map[string]error{}
	timedOut := false
	stopAt := func(rest []DumpFile) {
		timedOut = true
		for _, g := range rest {
			if _, failed := lastErr[g.DB]; !failed {
				untested = append(untested, g.DB)
			}
		}
	}
	for pass := 1; len(pending) > 0 && !timedOut; pass++ {
		var again []DumpFile
		progressed := false
		for i, f := range pending {
			if ctx.Err() != nil {
				if parent.Err() != nil {
					return restored, lastErr, untested, parent.Err()
				}
				stopAt(pending[i:])
				break
			}
			h.progress(PhaseRestoreTest, fmt.Sprintf("banco %s (%d de %d)", f.DB, restored+1, total), "items", int64(restored), int64(total))
			n, terr := try(f, pass)
			if terr != nil && ctx.Err() != nil { // cancelado, ou o tempo do teste acabou no meio deste banco
				if parent.Err() != nil {
					return restored, lastErr, untested, parent.Err()
				}
				stopAt(pending[i:])
				break
			}
			if terr != nil {
				lastErr[f.DB] = terr
				var ce countErr
				if errors.As(terr, &ce) { // falhou na conferência (tabelas a menos): tentar de novo não muda nada
					h.log("error", "teste de restauração: %s: %v", f.DB, terr)
					continue
				}
				if pass == 1 {
					h.log("warn", "teste de restauração: %s não restaurou agora (%v); tento de novo depois dos outros (pode depender de outro banco)", f.DB, terr)
				}
				again = append(again, f)
				continue
			}
			restored++
			progressed = true
			delete(lastErr, f.DB)
			if pass > 1 {
				h.log("info", "teste de restauração: %s restaurado na nova tentativa, com %d tabela(s)/coleção(ões) (igual à origem): dependia de outro banco", f.DB, n)
			} else {
				h.log("info", "teste de restauração: %s restaurado com %d tabela(s)/coleção(ões) (igual à origem)", f.DB, n)
			}
		}
		pending = again
		if !progressed {
			break
		}
	}
	return restored, lastErr, untested, nil
}

// restoreBudget é o tempo do teste de restauração real, pelo tamanho dos dumps (0.0.96): 20 minutos mais 15 por GiB,
// até 12 horas. Os 20 minutos fixos de antes não davam para bases grandes (com 3,6 GiB, o tempo acabou no 14º de 17
// bancos); restaurar leva perto de 5 minutos por GiB, e a folga cobre um disco mais lento.
func restoreBudget(o *Output) time.Duration {
	d := 20*time.Minute + time.Duration(float64(dumpBytes(o))/float64(1<<30)*float64(15*time.Minute))
	return min(d, 12*time.Hour).Round(time.Minute)
}

func dumpBytes(o *Output) int64 {
	var b int64
	for _, f := range o.Files {
		if f.DB != "" {
			b += f.Bytes
		}
	}
	return b
}

func fmtMinutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	if m%60 == 0 {
		return fmt.Sprintf("%dh", m/60)
	}
	return fmt.Sprintf("%dh%02d", m/60, m%60)
}

// countErr: o banco restaurou, mas com outra quantidade de tabelas/coleções.
type countErr struct{ msg string }

func (c countErr) Error() string { return c.msg }

// restoreAndCount restaura um dump no servidor descartável e confere a quantidade de tabelas/coleções.
func restoreAndCount(ctx context.Context, r Runner, rc Config, e engine, f DumpFile) (int64, error) {
	if err := restoreOne(ctx, r, rc, f); err != nil {
		return 0, fmt.Errorf("falha ao restaurar: %w", err)
	}
	n, err := e.count(ctx, r, rc, f.DB)
	if err != nil {
		return 0, fmt.Errorf("restaurado, mas não foi possível conferir: %w", err)
	}
	if f.Tables > 0 && n != f.Tables {
		return n, countErr{fmt.Sprintf("restaurado com %d tabela(s)/coleção(ões), a origem tinha %d", n, f.Tables)}
	}
	return n, nil
}

func countDumps(o *Output) int {
	n := 0
	for _, f := range o.Files {
		if f.DB != "" {
			n++
		}
	}
	return n
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func waitReady(ctx context.Context, r Runner, c Config) error {
	return waitReadyTick(ctx, r, c, nil)
}

// readyWait é o tempo máximo de espera até o banco aceitar conexões.
const readyWait = 4 * time.Minute

// waitReadyTick é waitReady informando, a cada tentativa, há quanto tempo espera (para a barra de andamento).
func waitReadyTick(ctx context.Context, r Runner, c Config, tick func(waited time.Duration)) error {
	start := time.Now()
	deadline := start.Add(readyWait)
	var last string
	for time.Now().Before(deadline) {
		if tick != nil {
			tick(time.Since(start))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var cmd Cmd
		switch c.Engine {
		case EngineMySQL, EngineMariaDB:
			// -h 127.0.0.1 força TCP: o servidor temporário da inicialização só escuta no socket
			cmd = Cmd{Args: wrap("mariadb-admin|mysqladmin", "-h", "127.0.0.1", "-u", "@@USER@@", "ping"), Env: mysqlEngine{}.env(c)}
		case EnginePostgres:
			cmd = Cmd{Args: wrap("pg_isready", "-h", "127.0.0.1", "-U", "@@USER@@"), Env: envFor(c)}
		default:
			cmd = Cmd{Args: wrap("mongosh|mongo", "--quiet", "--eval", "db.runCommand({ping:1}).ok"), Env: envFor(c)}
		}
		code, se, err := r.Run(ctx, Cmd{Args: cmd.Args, Env: cmd.Env, Stdout: io.Discard})
		if err == nil && code == 0 {
			if c.Engine == EngineMongo {
				out, _, _, _ := capture(ctx, r, cmd)
				if strings.TrimSpace(out) != "1" {
					time.Sleep(2 * time.Second)
					continue
				}
			}
			return nil
		}
		last = se
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("o servidor descartável não ficou pronto a tempo: %s", clip(last))
}

// definerRE acha as contas que criaram views, triggers, rotinas e eventos no dump (DEFINER=`usuário`@`host`).
var definerRE = regexp.MustCompile("DEFINER=`((?:[^`]|``){1,80})`@`((?:[^`]|``){1,255})`")

// definers lê, em fluxo, as contas usadas como DEFINER num dump do MySQL/MariaDB (sem repetir, no máximo 500).
func definers(path string) ([][2]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const keep = 700 // maior que o maior DEFINER possível: um que caia entre dois blocos aparece inteiro no seguinte
	seen := map[[2]string]bool{}
	var out [][2]string
	buf := make([]byte, 1<<20)
	var carry []byte
	for {
		n, rerr := f.Read(buf)
		chunk := append(carry, buf[:n]...)
		for _, m := range definerRE.FindAllSubmatch(chunk, -1) {
			k := [2]string{strings.ReplaceAll(string(m[1]), "``", "`"), strings.ReplaceAll(string(m[2]), "``", "`")}
			if !seen[k] && len(out) < 500 {
				seen[k] = true
				out = append(out, k)
			}
		}
		if len(chunk) > keep {
			chunk = chunk[len(chunk)-keep:]
		}
		carry = append([]byte(nil), chunk...)
		if rerr == io.EOF {
			return out, nil
		}
		if rerr != nil {
			return out, rerr
		}
	}
}

// sqlString põe um valor entre aspas simples para o MySQL/MariaDB.
func sqlString(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `''`, "\x00", "").Replace(v) + "'"
}

// createDefiners cria, no servidor DESCARTÁVEL, as contas usadas como DEFINER no dump, com todos os privilégios: sem elas,
// uma view que lê outra view (SQL SECURITY DEFINER) não é criada (erro 1449), e o teste falharia por uma conta que existe
// no servidor de origem. Nunca é usada na restauração num servidor de verdade.
func createDefiners(ctx context.Context, r Runner, c Config, path string) (int, error) {
	list, err := definers(path)
	if err != nil || len(list) == 0 {
		return 0, err
	}
	var b strings.Builder
	n := 0
	for _, d := range list {
		if d[0] == "root" || strings.HasPrefix(d[0], "mysql.") || strings.HasPrefix(d[0], "mariadb.") {
			continue // já existem no servidor novo
		}
		acc := sqlString(d[0]) + "@" + sqlString(d[1])
		fmt.Fprintf(&b, "CREATE USER IF NOT EXISTS %s IDENTIFIED BY %s;\nGRANT ALL PRIVILEGES ON *.* TO %s;\n", acc, sqlString(randHex(12)), acc)
		n++
	}
	if n == 0 {
		return 0, nil
	}
	code, se, err := r.Run(ctx, Cmd{Args: wrap("mariadb|mysql", "-u", "@@USER@@"), Env: mysqlEngine{}.env(c), Stdin: strings.NewReader(b.String()), Stdout: io.Discard})
	if err != nil {
		return 0, err
	}
	if code != 0 {
		return 0, fmt.Errorf("código %d: %s", code, clip(se))
	}
	return n, nil
}

func restoreOne(ctx context.Context, r Runner, c Config, f DumpFile) error {
	in, err := os.Open(f.Path)
	if err != nil {
		return err
	}
	defer in.Close()
	var cmd Cmd
	switch c.Engine {
	case EngineMySQL, EngineMariaDB:
		// o dump passa pelo mesmo filtro da restauração real (sem a linha do GTID_PURGED, que conflita entre bancos)
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(renameMySQLDump(in, pw, f.DB, f.DB, nil)) }()
		defer pr.Close()
		cmd = Cmd{Args: wrap("mariadb|mysql", "-u", "@@USER@@"), Env: mysqlEngine{}.env(c), Stdin: pr}
	case EnginePostgres:
		pe := pgEngine{}
		code, se, err := r.Run(ctx, Cmd{Args: wrap("psql", "-U", "@@USER@@", "-d", "postgres", "-c", `CREATE DATABASE "`+f.DB+`"`), Env: pe.env(c), Stdout: io.Discard})
		exists := strings.Contains(se, "already exists") // ex.: o banco "postgres" já vem com o servidor
		if err != nil || (code != 0 && !exists) {
			return fmt.Errorf("não foi possível criar o banco: %v %s", err, clip(se))
		}
		args := []string{"-U", "@@USER@@", "-d", f.DB, "--no-owner", "--no-privileges", "--exit-on-error"}
		if exists {
			args = append(args, "--clean", "--if-exists")
		}
		cmd = Cmd{Args: wrap("pg_restore", args...), Env: pe.env(c), Stdin: in}
	default:
		cmd = Cmd{Args: wrap("mongorestore", "--archive", "--gzip", "--drop"), Env: envFor(c), Stdin: in}
	}
	cmd.Stdout = io.Discard
	code, se, err := r.Run(ctx, cmd)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("código %d: %s", code, clip(se))
	}
	return nil
}
