package agentcore

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// Pacote atualizado no meio de um backup (0.0.72): o agente marca "ocupado" (com o PID), não reinicia enquanto o backup
// roda, e reinicia sozinho quando termina; um "ocupado" deixado por um processo que já morreu não conta.
func TestAtualizacaoEsperaOBackupTerminar(t *testing.T) {
	dir := t.TempDir()
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: t.TempDir(), BackupDir: t.TempDir()}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	exe := filepath.Join(t.TempDir(), "coruja-agent")
	os.WriteFile(exe, []byte("versão 1"), 0o755)

	var restarted atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		c.WatchUpgrade(ctx, dir, exe, 10*time.Millisecond, func() { restarted.Store(true) })
		close(done)
	}()
	wait := func(what string, cond func() bool) {
		t.Helper()
		for i := 0; i < 300 && !cond(); i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if !cond() {
			t.Fatal(what)
		}
	}

	if IsBusy(dir) {
		t.Fatal("sem backup, livre")
	}
	c.mu.Lock()
	c.active["backup-1"] = true
	c.mu.Unlock()
	wait("com backup, ocupado (arquivo com o PID)", func() bool { return IsBusy(dir) })
	if b, _ := os.ReadFile(filepath.Join(dir, BusyFile)); string(b) != strconv.Itoa(os.Getpid())+"\n" {
		t.Fatalf("conteúdo: %q", b)
	}

	// o pacote troca o executável (outro inode) com o backup rodando: nada de reiniciar
	tmp := exe + ".novo"
	os.WriteFile(tmp, []byte("versão 2, maior"), 0o755)
	os.Rename(tmp, exe)
	time.Sleep(100 * time.Millisecond)
	if restarted.Load() {
		t.Fatal("reiniciou no meio do backup")
	}

	c.mu.Lock()
	delete(c.active, "backup-1")
	c.mu.Unlock()
	wait("terminado o backup, reinicia para a versão nova", restarted.Load)
	<-done
	if _, err := os.Stat(filepath.Join(dir, BusyFile)); !os.IsNotExist(err) {
		t.Fatal("o arquivo de ocupado deveria sair")
	}

	// arquivo deixado por um agente que caiu: o PID não existe mais
	os.WriteFile(filepath.Join(dir, BusyFile), []byte("999999999\n"), 0o644)
	if IsBusy(dir) {
		t.Fatal("PID morto não conta como ocupado")
	}
}
