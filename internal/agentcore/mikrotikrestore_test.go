package agentcore

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/mikrotik"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// Restauração no equipamento pelo agente (0.0.65), num RouterOS de verdade (CORUJA_TEST_MIKROTIK=host, com o usuário
// "coruja"/Senha-Coruja-123 num grupo próprio e o admin com Admin-Teste-123): o agente lista os arquivos do backup,
// aplica o .backup (o roteador reinicia e volta) e o "zerar e aplicar" do export com o admin, e o job continua entrando.
func TestRestaurarNoRoteadorPeloAgente(t *testing.T) {
	host := os.Getenv("CORUJA_TEST_MIKROTIK")
	if host == "" {
		t.Skip("CORUJA_TEST_MIKROTIK não definido")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	jc := mikrotik.Config{Host: host, User: "coruja", Password: "Senha-Coruja-123", BackupPassword: "Backup-Senha-1"}
	r, err := mikrotik.Dial(ctx, jc)
	if err != nil {
		t.Fatal(err)
	}
	info, err := r.Info()
	if err != nil {
		t.Fatal(err)
	}
	jc.HostKey = info.HostKey
	exp, err := r.Export(info, true)
	if err != nil {
		t.Fatal(err)
	}
	var bk bytes.Buffer
	if _, err := r.Backup(ctx, jc.BackupPassword, &bk); err != nil {
		t.Fatal(err)
	}
	r.Close()

	// o arquivo do backup, como o job grava (na pasta do job no agente)
	dir := t.TempDir()
	name := "roteador-20261210-060000.tar.gz"
	os.MkdirAll(filepath.Join(dir, "rt"), 0o755)
	f, _ := os.Create(filepath.Join(dir, "rt", name))
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for n, body := range map[string][]byte{"rt/config-com-dados-sensiveis.rsc": exp, "rt/sede.backup": bk.Bytes(), "rt/info.txt": []byte("identidade: " + info.Identity)} {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write(body)
	}
	tw.Close()
	gz.Close()
	f.Close()

	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: t.TempDir(), BackupDir: dir}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.jobs = map[int64]*pb.JobSpec{7: {JobId: 7, Name: "roteador", Kind: "mikrotik", Mikrotik: &pb.MikrotikSpec{Host: jc.Host, User: jc.User,
		Password: jc.Password, HostKey: jc.HostKey, BackupPassword: jc.BackupPassword, Export: true, Binary: true}}}
	act := func(file, mode string, router *pb.MikrotikSpec) *pb.AgentAction {
		return &pb.AgentAction{Kind: "restore_mikrotik", JobId: 7, FileName: name, Subdir: "rt", Mikrotik: &pb.MikrotikRestore{File: file, Mode: mode, Router: router}}
	}
	al := func(a *pb.AgentAction) *actionLog { return &actionLog{c: c, act: a, m: NewMeter(nil)} }

	ms, err := c.archiveMembers(ctx, act("", "", nil), al(&pb.AgentAction{}))
	if err != nil || len(ms) != 3 {
		t.Fatalf("arquivos do backup: %v %v", ms, err)
	}

	// o .backup: o que foi feito depois some
	addAddr(t, ctx, jc, "depois-agente")
	a := act("sede.backup", mikrotik.ModeBackupLoad, nil)
	if err := c.restoreMikrotik(ctx, a, al(a)); err != nil {
		t.Fatal(err)
	}
	jc.HostKey = currentKey(t, ctx, jc)
	if hasAddr(t, ctx, jc, "depois-agente") {
		t.Fatal("o endereço criado depois do backup deveria ter sumido")
	}

	// zerar e aplicar o export, com o admin só para esta restauração; o usuário do job volta ao grupo dele
	c.jobs[7].Mikrotik.HostKey = jc.HostKey
	addAddr(t, ctx, jc, "depois-agente-2")
	a = act("config-com-dados-sensiveis.rsc", mikrotik.ModeResetApply, &pb.MikrotikSpec{User: "admin", Password: "Admin-Teste-123"})
	if err := c.restoreMikrotik(ctx, a, al(a)); err != nil {
		t.Fatal(err)
	}
	jc.HostKey = currentKey(t, ctx, jc)
	if hasAddr(t, ctx, jc, "depois-agente-2") || !hasAddr(t, ctx, jc, "antes") {
		t.Fatal("depois de zerar e aplicar, só a configuração do backup deveria existir")
	}
	r, err = mikrotik.Dial(ctx, jc)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if g := r.UserGroup("coruja"); g != "coruja-backup" {
		t.Fatalf("o usuário do job deveria voltar ao grupo dele: %q", g)
	}
	if id, _ := r.Info(); id.Identity != info.Identity {
		t.Fatalf("identidade: %q (era %q)", id.Identity, info.Identity)
	}
	// modo errado para o arquivo
	a = act("info.txt", mikrotik.ModeImport, nil)
	if err := c.restoreMikrotik(ctx, a, al(a)); err == nil || !strings.Contains(err.Error(), ".rsc") {
		t.Fatalf("info.txt não se restaura: %v", err)
	}
}

func currentKey(t *testing.T, ctx context.Context, c mikrotik.Config) string {
	t.Helper()
	c.HostKey, c.Export = "", true
	i, err := mikrotik.Test(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	return i.HostKey
}

func addAddr(t *testing.T, ctx context.Context, c mikrotik.Config, comment string) {
	t.Helper()
	if err := mikrotik.RunForTest(ctx, c, `/ip address add address=10.77.`+map[bool]string{true: "1", false: "2"}[comment == "depois-agente"]+`.1/24 interface=ether1 comment=`+comment); err != nil {
		t.Fatal(err)
	}
}

func hasAddr(t *testing.T, ctx context.Context, c mikrotik.Config, comment string) bool {
	t.Helper()
	out, err := mikrotik.OutputForTest(ctx, c, `:put [:len [/ip address find where comment="`+comment+`"]]`)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out) != "0"
}
