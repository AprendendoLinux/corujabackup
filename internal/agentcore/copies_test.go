package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// O Server reconhece o aviso que é só das cópias pelo começo do erro: os dois lados usam o mesmo texto.
func TestPrefixoDoAvisoDasCopias(t *testing.T) {
	if CopyWarnPrefix != store.CopyWarnPrefix {
		t.Fatal("agentcore.CopyWarnPrefix e store.CopyWarnPrefix diferentes")
	}
}

// Vários storages por job: o arquivo vai ao storage principal e a cada cópia (uma de rede, gravada pelo agente, e uma
// nuvem, pelo Server); com uma cópia falhando, a execução termina com aviso e o arquivo do agente é preservado.
func TestCopiasEmOutrosStorages(t *testing.T) {
	root, bk, dd := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv/a.txt"), "um")
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: root, BackupDir: bk, DestDir: dd}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	cfg, _ := json.Marshal(netdest.Config{Type: netdest.TypeLocal})
	cloudFails := true
	var cloudCalls []int64
	c.upload = func(ctx context.Context, spec *pb.JobSpec, runUID string, res Result, h Hooks, progress func(int)) (CloudInfo, error) {
		if spec.Dest == nil { // nuvem (pelo Server): falsa aqui
			cloudCalls = append(cloudCalls, spec.CopyId)
			if spec.CloudAccountId != 9 || spec.CloudFolder != "Nuvem/site" {
				t.Errorf("spec da cópia na nuvem errado: conta %d pasta %q", spec.CloudAccountId, spec.CloudFolder)
			}
			if cloudFails {
				return CloudInfo{}, errors.New("cota cheia")
			}
			return CloudInfo{Path: spec.CloudFolder + "/" + res.OutputName, Hash: "x", VerifiedBy: "sha1"}, nil
		}
		return c.uploadToCloud(ctx, spec, runUID, res, h, progress)
	}
	spec := &pb.JobSpec{JobId: 7, Name: "Site", Kind: "files", Enabled: true, Timezone: "UTC", Paths: []string{"/srv"}, DestSubdir: "site", Keep: 0,
		CloudAccountId: 2, CloudFolder: "principal", Dest: &pb.DestSpec{Type: "local", Config: cfg, Folder: "principal", Keep: 5},
		Copies: []*pb.CopySpec{
			{CopyId: 11, CloudAccountId: 3, CloudFolder: "copia", Label: "NAS 2", Dest: &pb.DestSpec{Type: "local", Config: cfg, Folder: "copia", Keep: 5, Direct: true}},
			{CopyId: 12, CloudAccountId: 9, CloudFolder: "Nuvem/site", Label: "Drive"},
		}}
	run := func() *pb.RunReport {
		t.Helper()
		now = now.Add(time.Hour)
		rr := c.execute(context.Background(), runReq{spec: spec, uid: now.Format("150405"), trigger: "manual"})
		if rr == nil {
			t.Fatal("sem relatório")
		}
		return rr
	}

	rr := run()
	if rr.Status != "warning" || rr.CloudStatus != "ok" || rr.Error != CopyWarnPrefix+"Drive (cota cheia)" {
		t.Fatalf("com a cópia na nuvem falhando: %s / %s\n%s", rr.Status, rr.CloudStatus, logText(rr))
	}
	if len(rr.Copies) != 2 || rr.Copies[0].Status != "ok" || rr.Copies[1].Status != "failed" || rr.Copies[1].Error != "cota cheia" || rr.Copies[0].CopyId != 11 {
		t.Fatalf("resultado das cópias: %+v", rr.Copies)
	}
	for _, d := range []string{"principal", "copia"} {
		if _, err := os.Stat(filepath.Join(dd, d, rr.OutputName)); err != nil {
			t.Fatalf("o arquivo deveria estar em %s: %v", d, err)
		}
	}
	if _, err := os.Stat(filepath.Join(bk, "site", rr.OutputName)); err != nil {
		t.Fatalf("com uma cópia falhando, o arquivo do agente fica (keep 0): %v", err)
	}
	if len(cloudCalls) != 1 || cloudCalls[0] != 12 {
		t.Fatalf("a nuvem deveria receber só a cópia 12: %v", cloudCalls)
	}

	cloudFails = false
	rr = run()
	if rr.Status != "ok" || len(rr.Copies) != 2 || rr.Copies[1].Status != "ok" || rr.Copies[1].Path != "Nuvem/site/"+rr.OutputName {
		t.Fatalf("com tudo certo: %s %+v\n%s", rr.Status, rr.Copies, logText(rr))
	}
	if _, err := os.Stat(filepath.Join(bk, "site", rr.OutputName)); !os.IsNotExist(err) {
		t.Fatalf("com o principal e as cópias conferidos, o arquivo do agente sai (keep 0): %v", err)
	}
}

// O incremental confere a cadeia também nas cópias: se falta uma parte numa cópia, o backup vira full.
func TestCopiaSemACadeiaViraFull(t *testing.T) {
	root, bk, dd := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv/a.txt"), "um")
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: root, BackupDir: bk, DestDir: dd}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC) // segunda-feira; o full é no domingo
	c.now = func() time.Time { return now }
	cfg, _ := json.Marshal(netdest.Config{Type: netdest.TypeLocal})
	spec := &pb.JobSpec{JobId: 8, Name: "Site", Kind: "files", Enabled: true, Timezone: "UTC", Paths: []string{"/srv"}, DestSubdir: "site", Keep: 10,
		BackupMode: ModeIncremental, CloudAccountId: 2, CloudFolder: "principal", Dest: &pb.DestSpec{Type: "local", Config: cfg, Folder: "principal", Keep: 5},
		Copies: []*pb.CopySpec{{CopyId: 11, CloudAccountId: 3, Label: "NAS 2", Dest: &pb.DestSpec{Type: "local", Config: cfg, Folder: "copia", Keep: 5}}}}
	run := func() *pb.RunReport {
		t.Helper()
		now = now.Add(time.Hour)
		return c.execute(context.Background(), runReq{spec: spec, uid: now.Format("150405"), trigger: "manual"})
	}
	full := run()
	write(t, filepath.Join(root, "srv/b.txt"), "dois")
	if inc := run(); inc.BackupKind != ModeIncremental || inc.Status != "ok" {
		t.Fatalf("segundo deveria ser incremental: %s %s\n%s", inc.Status, inc.BackupKind, logText(inc))
	}
	if err := os.Remove(filepath.Join(dd, "copia", full.OutputName)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "srv/c.txt"), "três")
	if novo := run(); novo.BackupKind != ModeFull || novo.Status != "ok" {
		t.Fatalf("sem o full na cópia, deveria virar full: %s %s\n%s", novo.Status, novo.BackupKind, logText(novo))
	}
}
