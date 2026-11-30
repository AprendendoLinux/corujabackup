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

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

func newState(t *testing.T) *State {
	t.Helper()
	st, err := NewState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func logText(rr *pb.RunReport) string {
	var b strings.Builder
	for _, l := range rr.Logs {
		b.WriteString(l.Text + "\n")
	}
	return b.String()
}

// O full da cadeia some da pasta do backup local: o próximo incremental vira full (com aviso), e a cadeia nova segue
// normal depois disso.
func TestFullSumiuViraFull(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv/a.txt"), "um")
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: root, BackupDir: bk}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC) // segunda-feira; o full é no domingo
	c.now = func() time.Time { return now }
	spec := &pb.JobSpec{JobId: 7, Name: "Site", Kind: "files", Enabled: true, Timezone: "UTC", Paths: []string{"/srv"}, DestSubdir: "site", Keep: 10, BackupMode: ModeIncremental, FullWeekday: 0}
	run := func() *pb.RunReport {
		t.Helper()
		now = now.Add(time.Hour)
		rr := c.execute(context.Background(), runReq{spec: spec, uid: now.Format("150405"), trigger: "manual"})
		if rr == nil {
			t.Fatal("sem relatório")
		}
		return rr
	}

	full := run()
	if full.Status != "ok" || full.BackupKind != ModeFull {
		t.Fatalf("primeiro: %s %s\n%s", full.Status, full.BackupKind, logText(full))
	}
	write(t, filepath.Join(root, "srv/b.txt"), "dois")
	inc := run()
	if inc.Status != "ok" || inc.BackupKind != ModeIncremental {
		t.Fatalf("segundo deveria ser incremental: %s %s\n%s", inc.Status, inc.BackupKind, logText(inc))
	}

	// alguém apaga o full à mão
	if err := os.Remove(filepath.Join(bk, "site", full.OutputName)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "srv/c.txt"), "três")
	novo := run()
	if novo.BackupKind != ModeFull || novo.Status != "warning" {
		t.Fatalf("sem o full, deveria virar full com aviso: %s %s\n%s", novo.Status, novo.BackupKind, logText(novo))
	}
	if l := logText(novo); !strings.Contains(l, full.OutputName) || !strings.Contains(l, "não foi encontrado") {
		t.Fatalf("o log deveria dizer o que sumiu:\n%s", l)
	}
	// a cadeia nova vale: o próximo é incremental de novo, sem aviso
	depois := run()
	if depois.Status != "ok" || depois.BackupKind != ModeIncremental {
		t.Fatalf("depois do full novo: %s %s\n%s", depois.Status, depois.BackupKind, logText(depois))
	}

	// um incremental do meio some: a cadeia também está quebrada
	if err := os.Remove(filepath.Join(bk, "site", depois.OutputName)); err != nil {
		t.Fatal(err)
	}
	if rr := run(); rr.BackupKind != ModeFull || rr.Status != "warning" || !strings.Contains(logText(rr), depois.OutputName) {
		t.Fatalf("sem um incremental da cadeia: %s %s\n%s", rr.Status, rr.BackupKind, logText(rr))
	}
}

func TestConfereCadeiaNoStorage(t *testing.T) {
	dest := t.TempDir()
	c := New(Config{HostRoot: "/", BackupDir: t.TempDir(), DestDir: dest}, newState(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	cfg, _ := json.Marshal(netdest.Config{Type: netdest.TypeLocal})
	spec := &pb.JobSpec{JobId: 1, CloudAccountId: 3, Dest: &pb.DestSpec{Config: cfg, Folder: "job"}}
	write(t, filepath.Join(dest, "job", "site-20261130-030000.tar.gz"), "x")
	snap := &Snapshot{Last: "site-20261130-040000-inc.tar.gz", Archives: []string{"site-20261130-030000.tar.gz", "site-20261130-040000-inc.tar.gz"}}
	cc, err := c.checkChain(context.Background(), spec, snap)
	if err != nil || len(cc.missing) != 1 || cc.missing[0] != "site-20261130-040000-inc.tar.gz" || !strings.Contains(cc.where, "storage") {
		t.Fatalf("%v %+v", err, cc)
	}
	write(t, filepath.Join(dest, "job", "site-20261130-040000-inc.tar.gz"), "y")
	if cc, err := c.checkChain(context.Background(), spec, snap); err != nil || len(cc.missing) != 0 {
		t.Fatalf("cadeia completa: %v %+v", err, cc)
	}
	// backup em pasta: não confere (cada pasta é completa e RunDir trata a falta da anterior)
	if cc, err := c.checkChainIfArchive(context.Background(), &pb.JobSpec{Format: FormatDir}, &Snapshot{Last: "site-20261130-030000"}); err != nil || len(cc.missing) != 0 {
		t.Fatalf("pasta: %v %+v", err, cc)
	}
}

// fluxo falso do Server: entrega um pedaço e termina
type oneChunk struct{ grpc.ClientStream }

func (oneChunk) Recv() (*pb.FetchChunk, error) { return &pb.FetchChunk{Size: 1}, nil }

func TestConfereCadeiaNaNuvem(t *testing.T) {
	c := New(Config{HostRoot: "/", BackupDir: t.TempDir()}, newState(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	spec := &pb.JobSpec{JobId: 1, CloudAccountId: 3}
	snap := &Snapshot{Last: "b-inc.tar.gz", Archives: []string{"a.tar.gz", "b-inc.tar.gz"}}

	if _, err := c.checkChain(context.Background(), spec, snap); err == nil {
		t.Fatal("sem Server conectado não dá para conferir")
	}
	var asked []string
	c.SetFetcher(func(_ context.Context, req *pb.FetchRequest) (grpc.ServerStreamingClient[pb.FetchChunk], error) {
		asked = append(asked, req.FileName)
		if req.Length != 1 {
			t.Errorf("a conferência deveria pedir só 1 byte: %+v", req)
		}
		if req.FileName == "a.tar.gz" {
			return nil, status.Error(codes.NotFound, "a.tar.gz não está mais na nuvem")
		}
		return oneChunk{}, nil
	})
	cc, err := c.checkChain(context.Background(), spec, snap)
	if err != nil || len(cc.missing) != 1 || cc.missing[0] != "a.tar.gz" || len(asked) != 2 {
		t.Fatalf("%v %+v %v", err, cc, asked)
	}
	if r := cc.brokenReason(); !strings.Contains(r, "a.tar.gz") || !strings.Contains(r, "nuvem") {
		t.Fatal(r)
	}
	// nuvem fora do ar (ou Server antigo): não dá para conferir, não é "faltando"
	c.SetFetcher(func(context.Context, *pb.FetchRequest) (grpc.ServerStreamingClient[pb.FetchChunk], error) {
		return nil, status.Error(codes.Unavailable, "a nuvem não respondeu")
	})
	if _, err := c.checkChain(context.Background(), spec, snap); err == nil {
		t.Fatal("erro da nuvem deveria ser 'não deu para conferir'")
	}
}

// Atualização para 0.0.36: o full saiu com o nome antigo (Server antigo, sem prefixo); quando o Server passa a enviar o
// prefixo <agente>_<job>, o próximo é incremental no nome novo, na mesma cadeia (a conferência acha o full antigo).
func TestAtualizacaoMantemACadeiaComONomeNovo(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv/a.txt"), "um")
	c := New(Config{HostRoot: root, BackupDir: bk}, newState(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	spec := &pb.JobSpec{JobId: 7, Name: "Site", Kind: "files", Enabled: true, Timezone: "UTC", Paths: []string{"/srv"}, DestSubdir: "site", Keep: 10, BackupMode: ModeIncremental}
	run := func() *pb.RunReport {
		now = now.Add(time.Hour)
		return c.execute(context.Background(), runReq{spec: spec, uid: now.Format("150405"), trigger: "manual"})
	}
	old := run()
	if old.OutputName != "site-20261130-040000.tar.gz" {
		t.Fatalf("sem prefixo do Server, o nome antigo: %s", old.OutputName)
	}
	spec.FilePrefix = "clubenaval337_site"
	write(t, filepath.Join(root, "srv/b.txt"), "dois")
	inc := run()
	if inc.Status != "ok" || inc.BackupKind != ModeIncremental || inc.OutputName != "clubenaval337_site_2026-11-30_05h-00m-00s_inc.tar.gz" {
		t.Fatalf("depois da atualização: %s %s %s\n%s", inc.Status, inc.BackupKind, inc.OutputName, logText(inc))
	}
	// o agente foi renomeado no painel: a cadeia com o nome velho não serviria ao incremental novo, então vira full
	spec.FilePrefix = "sede_site"
	if rr := run(); rr.BackupKind != ModeFull || rr.OutputName != "sede_site_2026-11-30_06h-00m-00s.tar.gz" || !strings.Contains(logText(rr), "mudou") {
		t.Fatalf("depois de renomear: %s %s\n%s", rr.BackupKind, rr.OutputName, logText(rr))
	}
	if rr := run(); rr.BackupKind != ModeIncremental {
		t.Fatalf("e segue incremental: %s\n%s", rr.BackupKind, logText(rr))
	}
}
