package agentcore

import (
	"context"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

func TestNumerosDoAndamentoDaRestauracao(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1.000", 88817: "88.817", 1234567: "1.234.567"} {
		if got := thousands(n); got != want {
			t.Fatalf("thousands(%d) = %q", n, got)
		}
	}
	if got := restoredNote(0, 88817, 0, ""); got != "procurando no backup os 88.817 item(ns) escolhidos" {
		t.Fatal(got)
	}
	if got := restoredNote(1500, 88817, 3<<30, "srv/ia/modelo.bin"); got != "1.500 de 88.817 itens restaurados (3.0 GiB) · srv/ia/modelo.bin" {
		t.Fatal(got)
	}
}

// O total que cresce (camadas da imagem aparecendo) não recomeça a fase; o próximo banco (done menor) recomeça.
func TestAndamentoDoBancoQuandoOTotalCresce(t *testing.T) {
	m := NewMeter(nil)
	p := dbProgress(m)
	p("creating_db", "baixando a imagem", "bytes", 100, 1000)
	p("creating_db", "baixando a imagem", "bytes", 600, 3000)
	if st := m.State(); st.Done != 600 || st.Total != 3000 || st.Phase != "creating_db" {
		t.Fatalf("total cresceu: %+v", st)
	}
	p("restoring_db", "banco a", "bytes", 900, 1000)
	p("restoring_db", "banco b", "bytes", 10, 500)
	if st := m.State(); st.Done != 10 || st.Total != 500 || st.Detail != "banco b" {
		t.Fatalf("próximo banco: %+v", st)
	}
}

// O caso real (0.0.69): o item pedido está depois de muito conteúdo no backup. A barra acompanha a leitura do backup
// (o que leva tempo), e não só o que é gravado: antes, ficava em 0% enquanto o agente atravessava o resto do arquivo.
func TestRestauracaoMedeALeituraDoBackup(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: root, HostWriteRoot: root, BackupDir: bk}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	big := make([]byte, 8<<20)
	rand.New(rand.NewSource(7)).Read(big) // não comprime: o .tar.gz tem ~8 MiB antes do item pedido
	write(t, filepath.Join(root, "aaa", "antes.bin"), string(big))
	write(t, filepath.Join(root, "zzz", "pedido.txt"), "o que o cliente quer de volta")
	ctx := context.Background()
	res, err := RunFiles(ctx, FilesJob{Name: "Med", Paths: []string{"/aaa", "/zzz"}, Subdir: "med", Keep: 3}, root, bk, time.UTC, time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC), discard())
	if err != nil {
		t.Fatal(err)
	}
	res.Snapshot.Blocks = nil // sem o mapa de blocos (backups antigos, ou outro servidor): leitura em fluxo
	if err := st.SaveCatalog(1, res.OutputName, res.Snapshot); err != nil {
		t.Fatal(err)
	}
	size := fileSize(filepath.Join(bk, "med", res.OutputName))
	var mu sync.Mutex
	var states []ProgressState
	m := NewMeter(func(s ProgressState) { mu.Lock(); states = append(states, s); mu.Unlock() })
	al := &actionLog{c: c, act: &pb.AgentAction{}, m: m}
	act := &pb.AgentAction{Kind: "restore_files", JobId: 1, FileName: res.OutputName, Subdir: "med", Size: size, Paths: []string{"/zzz/pedido.txt"}, Target: "med1"}
	if err := c.restoreFiles(WithMeter(ctx, m), act, al); err != nil {
		t.Fatal(err)
	}
	got := m.State()
	if got.Phase != PhaseRestoring || got.Total != size || got.Done < 8<<20 || got.Done > size {
		t.Fatalf("a barra deveria contar os ~8 MiB lidos do backup (de %d): %+v", size, got)
	}
	if !strings.HasPrefix(got.Detail, "1 de 1 itens restaurados") {
		t.Fatalf("detalhe: %q", got.Detail)
	}
	mu.Lock()
	first := states[0]
	mu.Unlock()
	if first.Phase != PhaseRestoring || first.Detail != "procurando no backup os 1 item(ns) escolhidos" || first.Total != size {
		t.Fatalf("começo: %+v", first)
	}
	if b, _ := os.ReadFile(filepath.Join(bk, "restores", "med1", "zzz", "pedido.txt")); string(b) != "o que o cliente quer de volta" {
		t.Fatalf("restaurado: %q", b)
	}
}
