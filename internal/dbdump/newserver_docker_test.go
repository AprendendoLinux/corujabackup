package dbdump

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/dockerapi"
)

// newServerFor cria o servidor novo e garante a limpeza (contêiner e volume de dados).
func newServerFor(t *testing.T, dk *dockerapi.Client, o NewServerOptions, lg *logs) Config {
	t.Helper()
	t.Cleanup(func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		_ = dk.Remove(ctx, o.Name)
		_ = dk.RemoveVolume(ctx, o.Name+"-dados")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cfg, err := NewServer(ctx, dk, o, lg.hooks())
	if err != nil {
		t.Fatalf("servidor novo: %v\n%s", err, strings.Join(lg.lines, "\n"))
	}
	return cfg
}

// Restauração num servidor de banco NOVO (0.0.65): o backup de um MySQL com views de uma conta que só existe na origem
// vira um contêiner permanente, com os mesmos bancos e nomes; as views funcionam (as contas DEFINER são criadas).
func TestServidorNovoMySQL(t *testing.T) {
	dk := dockerOrSkip(t)
	id := startSource(t, dk, "mysql:8.0", []string{"MYSQL_ROOT_PASSWORD=segredo-mysql"}, Config{Engine: EngineMySQL, User: "root", Password: "segredo-mysql"})
	r := DockerRunner{C: dk, Container: id}
	sql := "CREATE DATABASE app; USE app; CREATE TABLE t1 (id INT PRIMARY KEY, v VARCHAR(20)); INSERT INTO t1 VALUES (1,'um'),(2,'dois');" +
		"CREATE USER 'sistema'@'%' IDENTIFIED BY 'x'; GRANT ALL ON app.* TO 'sistema'@'%';" +
		"CREATE DEFINER='sistema'@'%' SQL SECURITY DEFINER VIEW v1 AS SELECT * FROM t1;" +
		"CREATE DEFINER='sistema'@'%' SQL SECURITY DEFINER VIEW v2 AS SELECT * FROM v1;"
	run(t, r, wrap("mysql", "-u", "@@USER@@"), []string{"CB_USER=root", "MYSQL_PWD=segredo-mysql"}, sql)
	src := Config{Engine: EngineMySQL, Mode: ModeDocker, Container: id, User: "root", Password: "segredo-mysql", Databases: []string{"app"}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var lg logs
	out, err := Run(ctx, src, r, dk, t.TempDir(), lg.hooks())
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lg.lines, "\n"))
	}
	name := fmt.Sprintf("coruja-teste-novo-%d", os.Getpid())
	cfg := newServerFor(t, dk, NewServerOptions{Engine: EngineMySQL, Version: out.Version, Name: name, Password: "senha-forte-do-teste"}, &lg)
	if cfg.Container != name || cfg.User != "root" {
		t.Fatalf("configuração do servidor novo: %+v", cfg)
	}
	nr := DockerRunner{C: dk, Container: name}
	if v := ServerVersion(ctx, nr, cfg); !strings.HasPrefix(v, "8.0") {
		t.Fatalf("versão do servidor novo: %q (o backup é %s)", v, out.Version)
	}
	for _, f := range out.Files {
		if f.DB != "app" {
			continue
		}
		if n, err := CreateDefinerAccounts(ctx, nr, cfg, f.Path); err != nil || n != 1 {
			t.Fatalf("contas DEFINER: %d %v", n, err)
		}
		n, err := RestoreInto(ctx, nr, cfg, f, "app", false, lg.hooks())
		if err != nil || n != 3 {
			t.Fatalf("restaurar no servidor novo: %d %v\n%s", n, err, strings.Join(lg.lines, "\n"))
		}
	}
	me := mysqlEngine{}
	if v, err := me.query(ctx, nr, cfg, "SELECT COUNT(*) FROM app.v2"); err != nil || strings.TrimSpace(v) != "2" {
		t.Fatalf("a view (de uma conta da origem) deveria funcionar no servidor novo: %q %v", v, err)
	}
	if o, _ := me.query(ctx, nr, cfg, "SELECT definer FROM information_schema.views WHERE table_schema='app' AND table_name='v1'"); !strings.HasPrefix(strings.TrimSpace(o), "sistema@") {
		t.Fatalf("no servidor novo, com o mesmo nome, as views mantêm o dono original: %q", o)
	}
	// é permanente: volume de dados, reinício automático, rede padrão
	in, err := dk.Inspect(ctx, name)
	if err != nil || !in.State.Running {
		t.Fatalf("o contêiner deveria estar rodando: %+v %v", in, err)
	}
	// o mesmo nome não é reaproveitado
	if _, err := NewServer(ctx, dk, NewServerOptions{Engine: EngineMySQL, Version: out.Version, Name: name, Password: "senha-forte-do-teste"}, lg.hooks()); err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Fatalf("nome repetido deveria ser recusado: %v", err)
	}
	if _, err := NewServer(ctx, dk, NewServerOptions{Engine: EngineMySQL, Name: name + "x", Password: "curta"}, lg.hooks()); err == nil {
		t.Fatal("senha curta deveria ser recusada")
	}
}

func TestServidorNovoPostgres(t *testing.T) {
	dk := dockerOrSkip(t)
	id := startSource(t, dk, "postgres:16", []string{"POSTGRES_PASSWORD=segredo-pg"}, Config{Engine: EnginePostgres, User: "postgres", Password: "segredo-pg"})
	r := DockerRunner{C: dk, Container: id}
	env := []string{"CB_USER=postgres", "PGPASSWORD=segredo-pg"}
	run(t, r, wrap("psql", "-U", "@@USER@@", "-d", "postgres", "-c", "CREATE DATABASE loja"), env, "")
	run(t, r, wrap("psql", "-U", "@@USER@@", "-d", "loja"), env, "CREATE TABLE p (id int); CREATE TABLE q (id int); INSERT INTO p VALUES (1);")
	src := Config{Engine: EnginePostgres, Mode: ModeDocker, Container: id, User: "postgres", Password: "segredo-pg", Databases: []string{"loja"}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var lg logs
	out, err := Run(ctx, src, r, dk, t.TempDir(), lg.hooks())
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lg.lines, "\n"))
	}
	name := fmt.Sprintf("coruja-teste-pg-%d", os.Getpid())
	cfg := newServerFor(t, dk, NewServerOptions{Engine: EnginePostgres, Version: out.Version, Name: name, Password: "senha-forte-do-teste"}, &lg)
	nr := DockerRunner{C: dk, Container: name}
	for _, f := range out.Files {
		if f.DB != "loja" {
			continue
		}
		if n, err := RestoreInto(ctx, nr, cfg, f, "loja", false, lg.hooks()); err != nil || n != 2 {
			t.Fatalf("restaurar no servidor novo: %d %v\n%s", n, err, strings.Join(lg.lines, "\n"))
		}
	}
}
