package agentcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
)

// Um chmod em massa (como o "chmod -R 777" semanal de um cliente) troca o ctime de todos os arquivos sem mudar o
// conteúdo (0.0.99). O incremental em pasta confere o conteúdo pelo SHA-256 e liga ao backup anterior o que não mudou,
// com as permissões novas no catálogo; um arquivo com o conteúdo trocado e o mtime antigo continua sendo copiado.
func TestIncrementalEmPastaComChmodEmMassa(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	src := filepath.Join(root, "srv")
	big := noise(200<<10, 5)
	write(t, filepath.Join(src, "grande.bin"), big)
	write(t, filepath.Join(src, "dir", "c.txt"), "c v1")
	write(t, filepath.Join(src, "trocado.txt"), "conteudo A")
	for _, f := range []string{"grande.bin", "dir/c.txt", "trocado.txt"} {
		os.Chmod(filepath.Join(src, f), 0o640)
	}
	dest := filepath.Join(bk, "pasta")
	t0 := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	run := func(day int, base *Snapshot) (Result, string) {
		t.Helper()
		tg, err := netdest.LocalTarget(dest)
		if err != nil {
			t.Fatal(err)
		}
		defer tg.Close()
		var logs []string
		h := Hooks{Logf: func(level, f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}
		j := FilesJob{Name: "Pasta", Paths: []string{"/srv"}, Subdir: "pasta", Keep: 3, inc: &incPlan{base: base}}
		res, err := RunDir(context.Background(), j, dirTarget{t: tg, dest: dest}, root, bk, time.UTC, t0.Add(time.Duration(day)*24*time.Hour), h)
		if err != nil {
			t.Fatalf("%v\n%s", err, strings.Join(logs, "\n"))
		}
		return res, strings.Join(logs, "\n")
	}
	r1, _ := run(0, nil)

	// o chmod em massa; e um arquivo com o mesmo tamanho, conteúdo novo e o mtime de antes (como um cp -p de outra versão)
	time.Sleep(20 * time.Millisecond)
	tr := filepath.Join(src, "trocado.txt")
	fi, _ := os.Stat(tr)
	write(t, tr, "conteudo B")
	os.Chtimes(tr, fi.ModTime(), fi.ModTime())
	for _, f := range []string{"grande.bin", "dir/c.txt", "trocado.txt"} {
		os.Chmod(filepath.Join(src, f), 0o777)
	}

	r2, log2 := run(1, r1.Snapshot)
	link := func(rel string) bool {
		a, _ := os.Stat(filepath.Join(dest, r1.OutputName, rel))
		b, _ := os.Stat(filepath.Join(dest, r2.OutputName, rel))
		return os.SameFile(a, b)
	}
	if !link("srv/grande.bin") || !link("srv/dir/c.txt") {
		t.Fatalf("só o chmod mudou: deveriam ser link físico\n%s", log2)
	}
	if link("srv/trocado.txt") {
		t.Fatal("o conteúdo mudou (com o mtime antigo): tem de ser copiado")
	}
	if b, _ := os.ReadFile(filepath.Join(dest, r2.OutputName, "srv", "trocado.txt")); string(b) != "conteudo B" {
		t.Fatalf("cópia do arquivo trocado: %q", b)
	}
	if r2.Kind != ModeIncremental || r2.BytesSource != int64(len("conteudo B")) {
		t.Fatalf("só o trocado deveria ser copiado: %+v", r2)
	}
	if !strings.Contains(log2, "2 desses arquivos tiveram só as permissões ou o dono alterados") {
		t.Fatalf("log:\n%s", log2)
	}
	files := filesMap(r2.Snapshot.Files)
	if m := files["/srv/grande.bin"]; os.FileMode(m.Mode).Perm() != 0o777 || m.H != filesMap(r1.Snapshot.Files)["/srv/grande.bin"].H {
		t.Fatalf("o catálogo fica com as permissões novas e o mesmo SHA-256: %+v", m)
	}

	// no dia seguinte, sem mudança nenhuma: tudo por link, sem reler a origem
	r3, log3 := run(2, r2.Snapshot)
	if r3.BytesSource != 0 || strings.Contains(log3, "desses arquivos tiveram só") {
		t.Fatalf("terceiro dia: %+v\n%s", r3, log3)
	}
}
