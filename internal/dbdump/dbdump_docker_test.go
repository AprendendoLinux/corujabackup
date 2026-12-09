package dbdump

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/dockerapi"
)

// Testes com contêineres REAIS (MySQL, MariaDB, PostgreSQL, MongoDB). Precisam do Docker e baixam imagens;
// rodam só com CORUJA_TEST_DOCKER=1 (e o socket montado).
func dockerOrSkip(t *testing.T) *dockerapi.Client {
	t.Helper()
	if os.Getenv("CORUJA_TEST_DOCKER") != "1" {
		t.Skip("CORUJA_TEST_DOCKER=1 não definido")
	}
	dk := dockerapi.New("")
	if !dk.Available(context.Background()) {
		t.Skip("Docker indisponível")
	}
	return dk
}

func startSource(t *testing.T, dk *dockerapi.Client, image string, env []string, c Config, cmd ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := dk.Pull(ctx, image); err != nil {
		t.Fatalf("pull %s: %v", image, err)
	}
	id, err := dk.Create(ctx, dockerapi.CreateOptions{Image: image, Env: env, Cmd: cmd, Memory: 2 << 30, Labels: map[string]string{"coruja.test": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dk.Remove(context.Background(), id) })
	if err := dk.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	c.Container, c.Mode = id, ModeDocker
	if err := waitReady(ctx, DockerRunner{C: dk, Container: id}, c); err != nil {
		t.Fatal(err)
	}
	return id
}

func run(t *testing.T, r Runner, args []string, env []string, stdin string) {
	t.Helper()
	var in io.Reader
	if stdin != "" {
		in = strings.NewReader(stdin)
	}
	code, se, err := r.Run(context.Background(), Cmd{Args: args, Env: env, Stdin: in, Stdout: io.Discard})
	if err != nil || code != 0 {
		t.Fatalf("exec %v: código %d %v %s", args[4:], code, err, se)
	}
}

type logs struct{ lines []string }

func (l *logs) hooks() Hooks {
	return Hooks{Logf: func(level, f string, a ...any) {
		l.lines = append(l.lines, level+": "+strings.TrimSpace(sprintf(f, a...)))
	}}
}

func sprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }

func runAndRestore(t *testing.T, dk *dockerapi.Client, cfg Config, wantDBs map[string]int64, ext string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	r, err := ResolveRunner(ctx, &cfg, dk)
	if err != nil {
		t.Fatal(err)
	}
	var lg logs
	dir := t.TempDir()
	out, err := Run(ctx, cfg, r, dk, dir, lg.hooks())
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lg.lines, "\n"))
	}
	got := map[string]int64{}
	for _, f := range out.Files {
		if f.DB != "" {
			got[f.DB] = f.Tables
			if !strings.HasSuffix(f.Name, ext) || f.Bytes == 0 || len(f.SHA256) != 64 {
				t.Errorf("arquivo inesperado: %+v", f)
			}
		}
	}
	if len(got) != len(wantDBs) {
		t.Fatalf("bancos salvos %v, esperado %v\n%s", got, wantDBs, strings.Join(lg.lines, "\n"))
	}
	for db, n := range wantDBs {
		if got[db] != n {
			t.Errorf("banco %s: %d tabela(s), esperado %d", db, got[db], n)
		}
	}
	var m Manifest
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil || json.Unmarshal(b, &m) != nil || m.Engine != cfg.Engine || len(m.Databases) == 0 || m.Version == "" {
		t.Fatalf("manifesto inválido: %v %s", err, b)
	}
	if err := RestoreTest(ctx, dk, cfg, out, lg.hooks()); err != nil {
		t.Fatalf("teste de restauração: %v\n%s", err, strings.Join(lg.lines, "\n"))
	}
	if !strings.Contains(strings.Join(lg.lines, "\n"), "igual à origem") {
		t.Fatalf("o teste de restauração deveria confirmar a igualdade:\n%s", strings.Join(lg.lines, "\n"))
	}
	restoreIntoServer(t, r, cfg, out, wantDBs)
}

// restoreIntoServer restaura cada banco no próprio servidor de origem: num banco novo, recusa nome existente e
// sobrescreve (apagando o que foi criado depois do backup).
func restoreIntoServer(t *testing.T, r Runner, cfg Config, out *Output, want map[string]int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var lg logs
	for _, f := range out.Files {
		if f.DB == "" || f.DB == "admin" || f.DB == "postgres" {
			continue
		}
		target := f.DB + "_rest"
		n, err := RestoreInto(ctx, r, cfg, f, target, false, lg.hooks())
		if err != nil {
			t.Fatalf("restaurar %s em %s: %v\n%s", f.DB, target, err, strings.Join(lg.lines, "\n"))
		}
		if n != want[f.DB] {
			t.Fatalf("%s: %d tabela(s) restaurada(s), esperado %d", target, n, want[f.DB])
		}
		if cfg.Engine == EngineMySQL || cfg.Engine == EngineMariaDB {
			// as views da cópia funcionam e são de quem restaurou (o dono original só tem permissão no banco original)
			me := mysqlEngine{}
			v, err := me.query(ctx, r, cfg, "SELECT COUNT(*) FROM information_schema.views WHERE table_schema='"+target+"'")
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(v) != "0" {
				if o, err := me.query(ctx, r, cfg, "SELECT COUNT(*) FROM information_schema.views WHERE table_schema='"+target+"' AND definer <> CURRENT_USER()"); err != nil || strings.TrimSpace(o) != "0" {
					t.Fatalf("views da cópia com outro dono: %q %v", o, err)
				}
				if _, err := me.query(ctx, r, cfg, "SELECT COUNT(*) FROM `"+target+"`.v2"); err != nil {
					t.Fatalf("view da cópia não funciona: %v", err)
				}
				if o, _ := me.query(ctx, r, cfg, "SELECT COUNT(*) FROM information_schema.views WHERE table_schema='"+f.DB+"' AND definer LIKE 'root@%'"); strings.TrimSpace(o) != "0" {
					t.Fatalf("as views do banco original mudaram de dono: %q", o)
				}
			}
		}
		if _, err := RestoreInto(ctx, r, cfg, f, target, false, lg.hooks()); err == nil || !strings.Contains(err.Error(), "já existe") {
			t.Fatalf("restaurar por cima sem permissão deveria ser recusado: %v", err)
		}
		// algo criado depois do backup some quando o banco é sobrescrito
		e := newEngine(cfg.Engine)
		switch cfg.Engine {
		case EngineMySQL, EngineMariaDB:
			if _, err := (mysqlEngine{}).query(ctx, r, cfg, "CREATE TABLE `"+target+"`.depois (id INT)"); err != nil {
				t.Fatal(err)
			}
		case EnginePostgres:
			if _, err := (pgEngine{}).query(ctx, r, cfg, target, "CREATE TABLE depois (id int)"); err != nil {
				t.Fatal(err)
			}
		case EngineMongo:
			if _, err := (mongoEngine{}).eval(ctx, r, cfg, `db.getSiblingDB("`+target+`").depois.insertOne({x:1})`); err != nil {
				t.Fatal(err)
			}
		}
		if n, _ := e.count(ctx, r, cfg, target); n != want[f.DB]+1 {
			t.Fatalf("a tabela extra devia existir antes de sobrescrever: %d", n)
		}
		n, err = RestoreInto(ctx, r, cfg, f, target, true, lg.hooks())
		if err != nil || n != want[f.DB] {
			t.Fatalf("sobrescrever %s: %d %v\n%s", target, n, err, strings.Join(lg.lines, "\n"))
		}
		if !ValidName(target) {
			t.Fatal(target)
		}
	}
	if _, err := RestoreInto(ctx, r, cfg, out.Files[0], "nome inválido;", false, lg.hooks()); err == nil {
		t.Fatal("nome inválido deveria ser recusado")
	}
}

func TestRenomearDumpMySQL(t *testing.T) {
	in := "-- MySQL dump\nCREATE DATABASE /*!32312 IF NOT EXISTS*/ `app` /*!40100 DEFAULT CHARACTER SET utf8mb4 */;\n\nUSE `app`;\n" +
		"INSERT INTO t VALUES ('USE `app`;'),('DEFINER=`x`@`%`');\n" +
		"/*!50013 DEFINER=`clubenaval12`@`%` SQL SECURITY DEFINER */\n" +
		"/*!50003 CREATE*/ /*!50017 DEFINER=`app`@`%`*/ /*!50003 TRIGGER tg BEFORE INSERT ON t FOR EACH ROW SET NEW.v = 1 */;;\n" +
		"CREATE DEFINER=`o``brien`@`localhost` PROCEDURE `p`()\n" +
		"/*!50106 CREATE*/ /*!50117 DEFINER=`app`@`%`*/ /*!50106 EVENT `ev` ON SCHEDULE EVERY 1 DAY DO SELECT 1 */ ;;\n"
	var b strings.Builder
	owned := 0
	if err := renameMySQLDump(strings.NewReader(in), &b, "app", "app_rest", &owned); err != nil {
		t.Fatal(err)
	}
	want := "-- MySQL dump\nCREATE DATABASE /*!32312 IF NOT EXISTS*/ `app_rest` /*!40100 DEFAULT CHARACTER SET utf8mb4 */;\n\nUSE `app_rest`;\n" +
		"INSERT INTO t VALUES ('USE `app`;'),('DEFINER=`x`@`%`');\n" +
		"/*!50013 DEFINER=CURRENT_USER SQL SECURITY DEFINER */\n" +
		"/*!50003 CREATE*/ /*!50017 DEFINER=CURRENT_USER*/ /*!50003 TRIGGER tg BEFORE INSERT ON t FOR EACH ROW SET NEW.v = 1 */;;\n" +
		"CREATE DEFINER=CURRENT_USER PROCEDURE `p`()\n" +
		"/*!50106 CREATE*/ /*!50117 DEFINER=CURRENT_USER*/ /*!50106 EVENT `ev` ON SCHEDULE EVERY 1 DAY DO SELECT 1 */ ;;\n"
	if b.String() != want || owned != 4 {
		t.Fatalf("%d %q", owned, b.String())
	}
	// com o mesmo nome (sobrescrever o original), o dump vai como está: os donos originais têm permissão nele
	b.Reset()
	owned = 0
	if err := renameMySQLDump(strings.NewReader(in), &b, "app", "app", &owned); err != nil || b.String() != in || owned != 0 {
		t.Fatalf("mesmo nome: %v %d", err, owned)
	}
}

func TestMySQLContainerDumpEDeRestauracao(t *testing.T) {
	dk := dockerOrSkip(t)
	cfg := Config{Engine: EngineMySQL, Mode: ModeDocker, Exclude: []string{"mysql"}}
	id := startSource(t, dk, "mysql:8.0", []string{"MYSQL_ROOT_PASSWORD=segredo-mysql"}, Config{Engine: EngineMySQL, User: "root", Password: "segredo-mysql"})
	r := DockerRunner{C: dk, Container: id}
	sql := "CREATE DATABASE app; CREATE DATABASE outro; USE app; CREATE TABLE t1 (id INT PRIMARY KEY, v VARCHAR(20)); CREATE TABLE t2 (id INT PRIMARY KEY); INSERT INTO t1 VALUES (1,'um'),(2,'dois'); USE outro; CREATE TABLE x (id INT);" +
		// views de uma conta que não existe no servidor descartável: a segunda lê a primeira (erro 1449 sem a conta)
		"CREATE USER 'sistema'@'%' IDENTIFIED BY 'x'; GRANT ALL ON app.* TO 'sistema'@'%'; USE app;" +
		"CREATE DEFINER='sistema'@'%' SQL SECURITY DEFINER VIEW v1 AS SELECT * FROM t1;" +
		"CREATE DEFINER='sistema'@'%' SQL SECURITY DEFINER VIEW v2 AS SELECT * FROM v1;"
	run(t, r, wrap("mysql", "-u", "@@USER@@"), []string{"CB_USER=root", "MYSQL_PWD=segredo-mysql"}, sql)
	cfg.Container = id
	runAndRestore(t, dk, cfg, map[string]int64{"app": 4, "outro": 1}, ".sql")
}

func TestMariaDBContainerDumpEDeRestauracao(t *testing.T) {
	dk := dockerOrSkip(t)
	id := startSource(t, dk, "mariadb:11.4", []string{"MARIADB_ROOT_PASSWORD=segredo-maria"}, Config{Engine: EngineMariaDB, User: "root", Password: "segredo-maria"})
	r := DockerRunner{C: dk, Container: id}
	run(t, r, wrap("mariadb|mysql", "-u", "@@USER@@"), []string{"CB_USER=root", "MYSQL_PWD=segredo-maria"},
		"CREATE DATABASE loja; USE loja; CREATE TABLE produtos (id INT PRIMARY KEY, nome TEXT); CREATE TABLE pedidos (id INT PRIMARY KEY); INSERT INTO produtos VALUES (1,'caneta');"+
			"CREATE USER 'loja'@'%' IDENTIFIED BY 'x'; GRANT ALL ON loja.* TO 'loja'@'%';"+
			"CREATE DEFINER='loja'@'%' SQL SECURITY DEFINER VIEW v1 AS SELECT * FROM produtos;"+
			"CREATE DEFINER='loja'@'%' SQL SECURITY DEFINER VIEW v2 AS SELECT * FROM v1;")
	cfg := Config{Engine: EngineMariaDB, Mode: ModeDocker, Container: id, Databases: []string{"loja"}}
	runAndRestore(t, dk, cfg, map[string]int64{"loja": 4}, ".sql")
}

func TestPostgresContainerDumpEDeRestauracao(t *testing.T) {
	dk := dockerOrSkip(t)
	id := startSource(t, dk, "postgres:17", []string{"POSTGRES_PASSWORD=segredo-pg"}, Config{Engine: EnginePostgres, User: "postgres", Password: "segredo-pg"})
	r := DockerRunner{C: dk, Container: id}
	env := []string{"CB_USER=postgres", "PGPASSWORD=segredo-pg"}
	run(t, r, wrap("psql", "-U", "@@USER@@", "-d", "postgres", "-c", "CREATE DATABASE clientes"), env, "")
	run(t, r, wrap("psql", "-U", "@@USER@@", "-d", "clientes"), env, "CREATE TABLE c (id serial PRIMARY KEY, nome text); CREATE TABLE d (id int); INSERT INTO c (nome) VALUES ('ana'),('bia'); CREATE ROLE leitura LOGIN;")
	cfg := Config{Engine: EnginePostgres, Mode: ModeDocker, Container: id}
	runAndRestore(t, dk, cfg, map[string]int64{"clientes": 2, "postgres": 0}, ".dump")
}

func TestMongoContainerDumpEDeRestauracao(t *testing.T) {
	dk := dockerOrSkip(t)
	id := startSource(t, dk, "mongo:7.0", nil, Config{Engine: EngineMongo})
	r := DockerRunner{C: dk, Container: id}
	run(t, r, wrap("mongosh|mongo", "--quiet", "--eval", `db.getSiblingDB("app").c1.insertOne({a:1}); db.getSiblingDB("app").c2.insertOne({b:2}); db.getSiblingDB("app").c2.insertOne({b:3});`), nil, "")
	cfg := Config{Engine: EngineMongo, Mode: ModeDocker, Container: id}
	runAndRestore(t, dk, cfg, map[string]int64{"app": 2, "admin": 1}, ".archive.gz")
}

func TestContainerInexistenteEBancoInvalido(t *testing.T) {
	dk := dockerOrSkip(t)
	if _, err := ResolveRunner(context.Background(), &Config{Engine: EngineMySQL, Mode: ModeDocker, Container: "nao-existe-xyz"}, dk); err == nil {
		t.Fatal("contêiner inexistente deveria falhar")
	}
	for _, bad := range []string{"", "-rf", "a b", "a;b", "x'y", strings.Repeat("a", 65)} {
		if ValidName(bad) {
			t.Errorf("aceitou nome de banco %q", bad)
		}
	}
	if err := (Config{Engine: "oracle", Mode: ModeDocker, Container: "x"}).validate(); err == nil {
		t.Fatal("motor desconhecido deveria falhar")
	}
}

// 0.0.60: o caso real do tokio e do dallas, num MySQL com GTID ligado.
//   - "quebrado" tem uma view que aponta para um banco que não existe mais: o dump normal falha, a nova tentativa com
//     --force salva o banco sem a view, com aviso, e os outros bancos não são afetados;
//   - "aaa" tem uma view que lê uma tabela de "zzz" (vem antes na ordem alfabética): o teste de restauração tenta de novo
//     depois dos outros e passa;
//   - com GTID, cada dump traz SET @@GLOBAL.GTID_PURGED, que precisa ser ignorado ao restaurar mais de um banco.
func TestMySQLViewQuebradaDependenciaEGTID(t *testing.T) {
	dk := dockerOrSkip(t)
	cfg := Config{Engine: EngineMySQL, Mode: ModeDocker, Exclude: []string{"mysql"}}
	id := startSource(t, dk, "mysql:8.0", []string{"MYSQL_ROOT_PASSWORD=segredo-gtid"}, Config{Engine: EngineMySQL, User: "root", Password: "segredo-gtid"},
		"mysqld", "--gtid-mode=ON", "--enforce-gtid-consistency=ON")
	r := DockerRunner{C: dk, Container: id}
	sql := "CREATE DATABASE zzz; CREATE TABLE zzz.socio (id INT PRIMARY KEY, nome VARCHAR(20)); INSERT INTO zzz.socio VALUES (1,'a'),(2,'b');" +
		"CREATE DATABASE aaa; CREATE TABLE aaa.consulta (id INT PRIMARY KEY, socio INT); CREATE VIEW aaa.v_socio AS SELECT c.id, s.nome FROM aaa.consulta c JOIN zzz.socio s ON s.id = c.socio;" +
		"CREATE DATABASE sumiu; CREATE TABLE sumiu.obra (id INT);" +
		"CREATE DATABASE quebrado; CREATE TABLE quebrado.t (id INT PRIMARY KEY); INSERT INTO quebrado.t VALUES (1),(2),(3); CREATE VIEW quebrado.v_obras AS SELECT * FROM sumiu.obra;" +
		"DROP DATABASE sumiu;"
	run(t, r, wrap("mysql", "-u", "@@USER@@"), []string{"CB_USER=root", "MYSQL_PWD=segredo-gtid"}, sql)
	cfg.Container = id
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	rr, err := ResolveRunner(ctx, &cfg, dk)
	if err != nil {
		t.Fatal(err)
	}
	var lg logs
	out, err := Run(ctx, cfg, rr, dk, t.TempDir(), lg.hooks())
	all := strings.Join(lg.lines, "\n")
	if err != nil {
		t.Fatalf("%v\n%s", err, all)
	}
	got := map[string]int64{}
	for _, f := range out.Files {
		if f.DB != "" {
			got[f.DB] = f.Tables
		}
	}
	if len(out.Failed) != 0 || got["quebrado"] == 0 || got["aaa"] == 0 || got["zzz"] == 0 {
		t.Fatalf("salvos %v, falhas %+v\n%s", got, out.Failed, all)
	}
	if out.Warnings == 0 || !strings.Contains(all, "SEM os objetos com erro") {
		t.Fatalf("o banco com a view quebrada deveria sair com aviso:\n%s", all)
	}
	if err := RestoreTest(ctx, dk, cfg, out, lg.hooks()); err != nil {
		t.Fatalf("teste de restauração: %v\n%s", err, strings.Join(lg.lines, "\n"))
	}
	t.Logf("log:\n%s", strings.Join(lg.lines, "\n"))
}
