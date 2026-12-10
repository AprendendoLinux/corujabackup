package dbdump

import "testing"

func TestAvisoDeVersaoEImagemDoServidorNovo(t *testing.T) {
	cases := []struct {
		engine, from, to string
		warn             bool
	}{
		{EngineMySQL, "9.0.1", "5.7.44", true},
		{EngineMySQL, "8.0.36", "8.0.40", false},
		{EngineMySQL, "8.0.36", "8.4.0", false},
		{EngineMySQL, "8.4.0", "8.0.36", true},
		{EngineMariaDB, "10.11.6-MariaDB", "11.4.2-MariaDB", false},
		{EnginePostgres, "16.2", "15.6", true},
		{EnginePostgres, "16.2", "16.1", false}, // no PostgreSQL, a versão menor não muda o formato
		{EngineMySQL, "desconhecida", "8.0", false},
	}
	for _, c := range cases {
		if got := CompatNote(c.engine, c.from, c.to) != ""; got != c.warn {
			t.Errorf("%s %s → %s: aviso=%v, esperado %v", c.engine, c.from, c.to, got, c.warn)
		}
	}
	for _, n := range []string{"mysql-restaurado", "db_1.novo"} {
		if !ValidContainerName(n) {
			t.Errorf("%q deveria valer", n)
		}
	}
	for _, n := range []string{"", "a", "-x", "com espaço", "x;rm"} {
		if ValidContainerName(n) {
			t.Errorf("%q não deveria valer", n)
		}
	}
	if d := dataDir(EnginePostgres, "postgres:16"); d != "/var/lib/postgresql/data" {
		t.Errorf("postgres 16: %s", d)
	}
	if d := dataDir(EnginePostgres, "postgres:18"); d != "/var/lib/postgresql" {
		t.Errorf("postgres 18: %s", d)
	}
}
