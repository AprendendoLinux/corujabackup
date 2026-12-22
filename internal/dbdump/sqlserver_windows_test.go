//go:build windows

package dbdump

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWindowsSQLServer precisa de uma instância local com os bancos loja e financeiro (CORUJA_TEST_MSSQL=SQLEXPRESS;
// CORUJA_TEST_MSSQL_USER e _PASS para testar também o login SQL). Sem a variável, é pulado.
func TestWindowsSQLServer(t *testing.T) {
	inst, ok := os.LookupEnv("CORUJA_TEST_MSSQL")
	if !ok {
		t.Skip("sem CORUJA_TEST_MSSQL")
	}
	ctx := context.Background()
	logs := []string{}
	h := Hooks{Logf: func(level, f string, a ...any) { logs = append(logs, level+": "+fmt.Sprintf(f, a...)) }}
	for _, auth := range []string{"integrado", "sql"} {
		cfg := Config{Engine: EngineSQLServer, Mode: ModeLocal, Host: inst, RestoreTest: RestoreFull}
		if auth == "sql" {
			cfg.User, cfg.Password = os.Getenv("CORUJA_TEST_MSSQL_USER"), os.Getenv("CORUJA_TEST_MSSQL_PASS")
			if cfg.User == "" {
				continue
			}
		}
		t.Run(auth, func(t *testing.T) {
			r, err := ResolveRunner(ctx, &cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			dbs, ver, err := ListDatabases(ctx, cfg, r)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("versão %s, bancos %v", ver, dbs)
			if !strings.HasPrefix(ver, "20") || strings.Contains(strings.Join(dbs, ","), "master") {
				t.Fatalf("versão/lista: %q %v", ver, dbs)
			}
			cfg.Databases = []string{"loja", "financeiro"}
			work := t.TempDir()
			out, err := Run(ctx, cfg, r, nil, filepath.Join(work, "dump"), h)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Files) != 2 || len(out.Failed) != 0 {
				t.Fatalf("arquivos: %+v falhas: %+v", out.Files, out.Failed)
			}
			var loja DumpFile
			for _, f := range out.Files {
				if f.DB == "loja" {
					loja = f
				}
			}
			if loja.Tables != 4 || !strings.HasSuffix(loja.Name, ".bak") {
				t.Fatalf("loja: %+v", loja)
			}
			if err := RestoreTestSameServer(ctx, r, cfg, out, h); err != nil {
				t.Fatal(err)
			}
			all, _, _ := ListDatabases(ctx, Config{Engine: EngineSQLServer, Mode: ModeLocal, Host: inst, User: cfg.User, Password: cfg.Password}, r)
			for _, d := range all {
				if strings.HasPrefix(d, "coruja_teste_") {
					t.Fatalf("o banco temporário ficou: %s", d)
				}
			}
			// com outro nome, ao lado do original
			n, err := RestoreInto(ctx, r, cfg, loja, "loja_copia", false, h)
			if err != nil || n != 4 {
				t.Fatalf("restaurar com outro nome: %d %v", n, err)
			}
			if _, err := RestoreInto(ctx, r, cfg, loja, "loja_copia", false, h); err == nil || !strings.Contains(err.Error(), "já existe") {
				t.Fatalf("deveria recusar o nome existente: %v", err)
			}
			// sobrescrevendo (o banco existente vira o do backup)
			if n, err := RestoreInto(ctx, r, cfg, loja, "loja_copia", true, h); err != nil || n != 4 {
				t.Fatalf("sobrescrever: %d %v", n, err)
			}
			if _, err := RestoreInto(ctx, r, cfg, loja, "master", true, h); err == nil {
				t.Fatal("o master não pode ser sobrescrito")
			}
			if err := DropDatabase(ctx, r, cfg, "loja_copia"); err != nil {
				t.Fatal(err)
			}
		})
	}
	// instância que não existe
	cfg := Config{Engine: EngineSQLServer, Mode: ModeLocal, Host: "NAOEXISTE"}
	r, _ := ResolveRunner(ctx, &cfg, nil)
	if _, _, err := ListDatabases(ctx, cfg, r); err == nil || !strings.Contains(err.Error(), "não existe nesta máquina") {
		t.Fatalf("instância inexistente: %v", err)
	}
	// login sem permissão de backup: o Testar conexão avisa antes, com o que fazer
	if sa := os.Getenv("CORUJA_TEST_MSSQL_USER"); sa != "" {
		admin := Config{Engine: EngineSQLServer, Mode: ModeLocal, Host: inst, User: sa, Password: os.Getenv("CORUJA_TEST_MSSQL_PASS")}
		db, err := mssqlOpen(ctx, admin)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		pass := "Lim1t@do-" + fmt.Sprint(os.Getpid())
		_, _ = db.ExecContext(ctx, "IF SUSER_ID('coruja_limitado') IS NOT NULL DROP LOGIN coruja_limitado")
		if _, err := db.ExecContext(ctx, "CREATE LOGIN coruja_limitado WITH PASSWORD = '"+pass+"', CHECK_POLICY = OFF"); err != nil {
			t.Fatal(err)
		}
		defer db.ExecContext(ctx, "DROP LOGIN coruja_limitado")
		lim := Config{Engine: EngineSQLServer, Mode: ModeLocal, Host: inst, User: "coruja_limitado", Password: pass, Databases: []string{"loja"}}
		if _, _, err := ListDatabases(ctx, lim, r); err == nil || !strings.Contains(err.Error(), "sem permissão de backup em: loja") || !strings.Contains(err.Error(), "db_backupoperator") {
			t.Fatalf("login sem permissão: %v", err)
		}
		if out, err := Run(ctx, lim, r, nil, filepath.Join(t.TempDir(), "dump"), h); err == nil || out != nil || !strings.Contains(err.Error(), "sem permissão no SQL Server") {
			t.Fatalf("backup sem permissão: %v %+v", err, out)
		}
	}
	// outra máquina
	if _, ok := SQLServerInstance(`servidor2\SQLEXPRESS`); ok {
		t.Fatal("instância de outra máquina deveria ser recusada")
	}
	t.Log(strings.Join(logs, "\n"))
}

// TestWindowsClientesNativos: MySQL/MariaDB e PostgreSQL instalados na máquina, pelo modo rede em localhost, com os
// clientes achados nas pastas de instalação (CORUJA_TEST_MARIA_PASS e CORUJA_TEST_PG_PASS; sem elas, pula).
func TestWindowsClientesNativos(t *testing.T) {
	ctx := context.Background()
	cases := []struct{ engine, user, env, db string }{
		{EngineMariaDB, "root", "CORUJA_TEST_MARIA_PASS", "loja_maria"},
		{EnginePostgres, "postgres", "CORUJA_TEST_PG_PASS", "loja_pg"},
	}
	for _, c := range cases {
		pass, ok := os.LookupEnv(c.env)
		if !ok {
			continue
		}
		t.Run(c.engine, func(t *testing.T) {
			var logs []string
			h := Hooks{Logf: func(level, f string, a ...any) { logs = append(logs, level+": "+fmt.Sprintf(f, a...)) }}
			defer func() { t.Log(strings.Join(logs, "\n")) }()
			cfg := Config{Engine: c.engine, Mode: ModeNetwork, Host: "localhost", User: c.user, Password: pass, Databases: []string{c.db}}
			r, err := ResolveRunner(ctx, &cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			dbs, ver, err := ListDatabases(ctx, Config{Engine: c.engine, Mode: ModeNetwork, Host: "localhost", User: c.user, Password: pass}, r)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("versão %s, bancos %v", ver, dbs)
			out, err := Run(ctx, cfg, r, nil, filepath.Join(t.TempDir(), "dump"), h)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Files) == 0 || out.Files[0].Tables != 3 {
				t.Fatalf("arquivos: %+v", out.Files)
			}
			if err := RestoreTestSameServer(ctx, r, cfg, out, h); err != nil {
				t.Fatal(err)
			}
			n, err := RestoreInto(ctx, r, cfg, out.Files[0], c.db+"_copia", false, h)
			if err != nil || n != 3 {
				t.Fatalf("restaurar com outro nome: %d %v", n, err)
			}
			if err := DropDatabase(ctx, r, cfg, c.db+"_copia"); err != nil {
				t.Fatal(err)
			}
			all, _, _ := ListDatabases(ctx, Config{Engine: c.engine, Mode: ModeNetwork, Host: "localhost", User: c.user, Password: pass}, r)
			for _, d := range all {
				if strings.HasPrefix(d, "coruja_teste_") || d == c.db+"_copia" {
					t.Fatalf("sobrou o banco %s", d)
				}
			}
		})
	}
	// cliente que não existe nesta máquina
	if _, err := findTool("cliente-que-nao-existe"); err == nil || !strings.Contains(err.Error(), "não encontrado") {
		t.Fatalf("cliente inexistente: %v", err)
	}
}
