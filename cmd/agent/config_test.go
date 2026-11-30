package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArquivoDeConfiguracao(t *testing.T) {
	p := filepath.Join(t.TempDir(), "coruja-agent.conf")
	os.WriteFile(p, []byte("# comentário\n\nTOKEN=\"cb1.abc\"\nPORTA = 24000\nCORUJA_BACKUP_DIR='/srv/bk'\nCORUJA_ALLOWED_PATHS=/etc,/srv\nCHAVE_ESTRANHA=1\n"), 0o600)
	t.Setenv("CORUJA_LISTEN", "")
	os.Unsetenv("CORUJA_LISTEN")
	t.Setenv("CORUJA_BACKUP_DIR", "")
	os.Unsetenv("CORUJA_BACKUP_DIR")
	t.Setenv("CORUJA_ALLOWED_PATHS", "/ja/definido") // o ambiente vale mais que o arquivo
	vals, err := readConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyConfig(p, vals, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("CORUJA_LISTEN") != ":24000" || os.Getenv("CORUJA_BACKUP_DIR") != "/srv/bk" || os.Getenv("CORUJA_ALLOWED_PATHS") != "/ja/definido" {
		t.Fatalf("ambiente: %q %q %q", os.Getenv("CORUJA_LISTEN"), os.Getenv("CORUJA_BACKUP_DIR"), os.Getenv("CORUJA_ALLOWED_PATHS"))
	}
	if os.Getenv("TOKEN") != "" || configToken(p) != "cb1.abc" {
		t.Fatal("o token é lido do arquivo, sem ir para o ambiente")
	}
	// token vazio (recém-instalado): configToken devolve "" e o agente espera
	os.WriteFile(p, []byte("TOKEN=\nPORTA=23847\n"), 0o600)
	if configToken(p) != "" {
		t.Fatal("token vazio")
	}
	for _, bad := range []string{"PORTA=0\n", "PORTA=70000\n", "PORTA=abc\n"} {
		os.WriteFile(p, []byte(bad), 0o600)
		v, _ := readConfig(p)
		if err := applyConfig(p, v, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil || !strings.Contains(err.Error(), "PORTA inválida") {
			t.Errorf("%q deveria ser recusada: %v", bad, err)
		}
	}
	os.WriteFile(p, []byte("sem igual\n"), 0o600)
	if _, err := readConfig(p); err == nil || !strings.Contains(err.Error(), "linha 1") {
		t.Fatal("linha inválida:", err)
	}
}
