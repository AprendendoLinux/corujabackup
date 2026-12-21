package db

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSplitSQL(t *testing.T) {
	got := splitSQL("-- c\nCREATE TABLE a (\n x INT\n);\n\nINSERT INTO a VALUES (1);\n")
	want := []string{"CREATE TABLE a (\n x INT\n);", "INSERT INTO a VALUES (1);"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

// Teste de integração: roda só se CORUJA_TEST_DSN apontar para um banco MySQL descartável.
func TestMigrateIdempotente(t *testing.T) {
	dsn := os.Getenv("CORUJA_TEST_DSN")
	if dsn == "" {
		t.Skip("CORUJA_TEST_DSN não definido")
	}
	ctx := context.Background()
	d, err := Open(ctx, dsn, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.Exec("SET FOREIGN_KEY_CHECKS=0")
	for _, tb := range []string{"trusted_devices", "ad_mapping_teams", "fed_mapping_teams", "user_teams", "team_storages", "job_recipients", "router_notify", "notify_senders", "restore_logs", "restores", "problems", "agent_notify", "notifications", "notification_rules", "notification_channels", "job_notify", "run_copies", "run_logs", "runs", "job_copies", "jobs", "dest_accesses", "cloud_accounts", "fed_role_mappings", "fed_providers", "ad_role_mappings", "audit_log", "enrollment_tokens", "agents", "sessions", "mfa_email_codes", "users", "teams", "settings", "schema_migrations"} {
		d.Exec("DROP TABLE IF EXISTS " + tb)
	}
	d.Exec("SET FOREIGN_KEY_CHECKS=1")
	a, err := Migrate(ctx, d)
	if err != nil || len(a) == 0 {
		t.Fatalf("primeira migração: %v %v", a, err)
	}
	b, err := Migrate(ctx, d)
	if err != nil || len(b) != 0 {
		t.Fatalf("segunda migração deveria ser vazia: %v %v", b, err)
	}
	var n int
	if err := d.QueryRow("SELECT COUNT(*) FROM settings WHERE k='brand.name'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("configuração padrão ausente: %v %d", err, n)
	}
}

func TestMigrateRecusaBancoMaisNovo(t *testing.T) {
	dsn := os.Getenv("CORUJA_TEST_DSN")
	if dsn == "" {
		t.Skip("CORUJA_TEST_DSN não definido")
	}
	ctx := context.Background()
	d, err := Open(ctx, dsn, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	d.Exec("INSERT INTO schema_migrations (version) VALUES ('999_do_futuro')")
	_, err = Migrate(ctx, d)
	d.Exec("DELETE FROM schema_migrations WHERE version='999_do_futuro'")
	if err == nil || !strings.Contains(err.Error(), "MAIS NOVA") {
		t.Fatalf("esperava recusa: %v", err)
	}
}
