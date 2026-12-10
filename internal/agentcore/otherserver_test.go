package agentcore

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// Restaurar em outro servidor (0.0.65): o agente B não conhece o job do agente A; com a spec do job na ação, lê o
// backup do storage (nunca do próprio disco), monta o catálogo e restaura. Sem a spec, recusa.
func TestRestaurarPorOutroServidor(t *testing.T) {
	dd := t.TempDir() // o storage, visível aos dois
	cfg, _ := json.Marshal(netdest.Config{Type: netdest.TypeLocal})
	spec := &pb.JobSpec{JobId: 7, Name: "Site", Kind: "files", Enabled: true, Timezone: "UTC", Paths: []string{"/srv"}, DestSubdir: "site", Keep: 0,
		CloudAccountId: 2, CloudFolder: "principal", Dest: &pb.DestSpec{Type: "local", Config: cfg, Folder: "principal", Keep: 5}}

	rootA, bkA := t.TempDir(), t.TempDir()
	write(t, filepath.Join(rootA, "srv/a.txt"), "conteúdo de A")
	write(t, filepath.Join(rootA, "srv/sub/b.txt"), "b")
	stA, _ := NewState(t.TempDir())
	a := New(Config{HostRoot: rootA, BackupDir: bkA, DestDir: dd}, stA, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.now = func() time.Time { return time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC) }
	rr := a.execute(context.Background(), runReq{spec: spec, uid: "r1", trigger: "manual"})
	if rr == nil || rr.Status != "ok" {
		t.Fatalf("backup em A: %+v", rr)
	}

	rootB, bkB := t.TempDir(), t.TempDir()
	stB, _ := NewState(t.TempDir())
	b := New(Config{HostRoot: rootB, HostWriteRoot: rootB, BackupDir: bkB, DestDir: dd}, stB, slog.New(slog.NewTextHandler(io.Discard, nil)))
	sub := "restaurar-de-outros/job-7"
	// uma sobra adulterada no disco de B não é usada: o arquivo vem do storage, conferido
	write(t, filepath.Join(bkB, sub, rr.OutputName), "lixo")
	act := &pb.AgentAction{Kind: "restore_files", JobId: 7, FileName: rr.OutputName, Sha256: rr.Sha256, Subdir: sub, Paths: []string{"/srv"}, Target: "de-a"}
	al := &actionLog{c: b, act: &pb.AgentAction{}}
	if err := b.restoreFiles(context.Background(), act, al); err == nil {
		t.Fatal("sem a spec do job, B não tem de onde ler o backup")
	}
	act.SourceJob = spec
	if err := b.restoreFiles(context.Background(), act, al); err != nil {
		t.Fatalf("restaurar em B: %v", err)
	}
	out := tree(t, filepath.Join(bkB, "restores", "de-a"))
	if out["srv/a.txt"] != "conteúdo de A" || out["srv/sub/b.txt"] != "b" {
		t.Fatalf("restaurado em B: %v", out)
	}
	// nos mesmos caminhos do original, em B (reconstruir o servidor perdido)
	act.Target, act.Original, act.Paths = "", true, []string{"/srv/a.txt"}
	if err := b.restoreFiles(context.Background(), act, al); err != nil {
		t.Fatalf("restaurar no caminho original em B: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(rootB, "srv/a.txt")); string(got) != "conteúdo de A" {
		t.Fatalf("caminho original em B: %q", got)
	}
	// a spec só vale para o job da ação
	other := &pb.AgentAction{Kind: "restore_files", JobId: 8, FileName: rr.OutputName, Subdir: sub, Paths: []string{"/srv"}, Target: "x", SourceJob: spec}
	if s, foreign := b.specOf(other); s != nil || foreign {
		t.Fatalf("spec de outro job aceita: %v %v", s, foreign)
	}
	if !strings.Contains(rr.OutputName, ".tar.gz") {
		t.Fatalf("nome inesperado: %s", rr.OutputName)
	}
}
