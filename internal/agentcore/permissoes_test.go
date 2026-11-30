package agentcore

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// "Liberar permissões (777)" na restauração: na pasta nova de restores/ e na extração, tudo fica 777 (com chmod explícito,
// apesar da umask); numa pasta escolhida ou no local original, só os itens escolhidos e o que há dentro deles, nunca as
// pastas acima. Sem a opção, cada item volta com as permissões do backup.
func TestRestauracaoComPermissoesAbertas(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv/app/a.txt"), "a")
	write(t, filepath.Join(root, "srv/app/sub/b.sh"), "b")
	write(t, filepath.Join(root, "srv/outro.txt"), "c")
	for p, m := range map[string]os.FileMode{"srv/app/a.txt": 0o600, "srv/app/sub/b.sh": 0o700, "srv/outro.txt": 0o600, "srv/app/sub": 0o700, "srv/app": 0o750, "srv": 0o750} {
		if err := os.Chmod(filepath.Join(root, p), m); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: root, HostWriteRoot: root, BackupDir: bk}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	logSink(c)
	ctx := context.Background()
	res, err := RunFiles(ctx, FilesJob{Name: "Perm", Paths: []string{"/srv"}, Subdir: "perm", Keep: 5}, root, bk, time.UTC, time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC), discard())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCatalog(1, res.OutputName, res.Snapshot); err != nil {
		t.Fatal(err)
	}
	mode := func(p string) os.FileMode {
		t.Helper()
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}
	run := func(a *pb.AgentAction) {
		t.Helper()
		a.JobId, a.FileName, a.Subdir, a.Sha256 = 1, res.OutputName, "perm", res.SHA256
		var err error
		if a.Kind == "extract" {
			err = c.extract(ctx, a, &actionLog{c: c, act: a})
		} else {
			err = c.restoreFiles(ctx, a, &actionLog{c: c, act: a})
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	// sem a opção: as permissões do backup
	run(&pb.AgentAction{Kind: "restore_files", Paths: []string{"/srv/app"}, Target: "fechada"})
	if m := mode(filepath.Join(bk, "restores/fechada/srv/app/a.txt")); m != 0o600 {
		t.Fatalf("sem a opção, a.txt deveria continuar 600: %o", m)
	}

	// pasta nova de restores/: tudo 777, inclusive as pastas criadas no caminho e a própria pasta
	run(&pb.AgentAction{Kind: "restore_files", Paths: []string{"/srv/app"}, Target: "aberta", OpenPerms: true})
	for _, p := range []string{"", "srv", "srv/app", "srv/app/a.txt", "srv/app/sub", "srv/app/sub/b.sh"} {
		if m := mode(filepath.Join(bk, "restores/aberta", p)); m != 0o777 {
			t.Fatalf("restores/aberta/%s deveria ser 777: %o", p, m)
		}
	}
	if m := mode(filepath.Join(bk, "restores")); m&0o005 != 0o005 {
		t.Fatalf("restores/ deveria ser atravessável por todos: %o", m)
	}

	// extração do backup inteiro: tudo 777
	run(&pb.AgentAction{Kind: "extract", Target: "extraida", OpenPerms: true})
	for _, p := range []string{"", "srv", "srv/outro.txt", "srv/app/sub/b.sh"} {
		if m := mode(filepath.Join(bk, "restores/extraida", p)); m != 0o777 {
			t.Fatalf("restores/extraida/%s deveria ser 777: %o", p, m)
		}
	}

	// pasta escolhida do servidor: só o que foi restaurado; a pasta escolhida continua como estava
	dst := filepath.Join(root, "dst")
	if err := os.MkdirAll(dst, 0o750); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dst, 0o750)
	run(&pb.AgentAction{Kind: "restore_files", Paths: []string{"/srv/app/sub"}, DestDir: "/dst", OpenPerms: true})
	if m := mode(dst); m != 0o750 {
		t.Fatalf("a pasta escolhida não pode mudar: %o", m)
	}
	for _, p := range []string{"sub", "sub/b.sh"} {
		if m := mode(filepath.Join(dst, p)); m != 0o777 {
			t.Fatalf("dst/%s deveria ser 777: %o", p, m)
		}
	}

	// local original: só o item escolhido; as pastas acima dele (como seria o /etc) ficam como estão
	run(&pb.AgentAction{Kind: "restore_files", Paths: []string{"/srv/app/a.txt"}, Original: true, OpenPerms: true})
	if m := mode(filepath.Join(root, "srv/app/a.txt")); m != 0o777 {
		t.Fatalf("a.txt restaurado no original deveria ser 777: %o", m)
	}
	for p, want := range map[string]os.FileMode{"srv": 0o750, "srv/app": 0o750, "srv/app/sub/b.sh": 0o700, "srv/outro.txt": 0o600} {
		if m := mode(filepath.Join(root, p)); m != want {
			t.Fatalf("%s não foi restaurado e não pode mudar: %o (era %o)", p, m, want)
		}
	}
}
