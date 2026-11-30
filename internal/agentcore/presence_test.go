package agentcore

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

func TestBackupFilesListaLocalEStorage(t *testing.T) {
	bk, dest := t.TempDir(), t.TempDir()
	c := New(Config{HostRoot: "/", BackupDir: bk, DestDir: dest}, newState(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	cfg, _ := json.Marshal(netdest.Config{Type: netdest.TypeLocal})
	c.SyncJobs([]*pb.JobSpec{{JobId: 5, Name: "Site", Kind: "files", DestSubdir: "site", CloudAccountId: 2, Dest: &pb.DestSpec{Config: cfg, Folder: "job"}}})
	write(t, filepath.Join(bk, "site", "srv_site_2026-11-26_03h-00m-00s.tar.gz"), "x")
	write(t, filepath.Join(bk, "site", "anotacoes.txt"), "não é backup")
	write(t, filepath.Join(dest, "job", "srv_site_2026-11-26_03h-00m-00s.tar.gz"), "x")
	write(t, filepath.Join(dest, "job", "site-20261120-030000-inc.tar.gz"), "nome antigo")
	os.MkdirAll(filepath.Join(dest, "job", "srv_site_2026-11-27_03h-00m-00s", "etc"), 0o755) // backup em pasta
	raw, err := c.backupFiles(context.Background(), []byte(`{"job_id":5}`))
	if err != nil {
		t.Fatal(err)
	}
	var r BackupFilesResult
	json.Unmarshal(raw, &r)
	sort.Strings(r.Dest)
	if strings.Join(r.Local, ",") != "srv_site_2026-11-26_03h-00m-00s.tar.gz" || !r.HasDest || r.DestError != "" ||
		strings.Join(r.Dest, ",") != "site-20261120-030000-inc.tar.gz,srv_site_2026-11-26_03h-00m-00s.tar.gz,srv_site_2026-11-27_03h-00m-00s" {
		t.Fatalf("%+v", r)
	}
	if _, err := c.backupFiles(context.Background(), []byte(`{"job_id":99}`)); err == nil {
		t.Fatal("job desconhecido")
	}
}
