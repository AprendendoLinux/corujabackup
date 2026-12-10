package agentcore

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/dbdump"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// Só os arquivos do dump (0.0.65): o agente de outro servidor busca o backup de banco no storage, confere e grava o
// dump de cada banco escolhido numa pasta de restauração, sem tocar em banco nenhum.
func TestDumpsNumaPastaPorOutroServidor(t *testing.T) {
	dd := t.TempDir()
	name := "bancos-20261210-030000.tar.gz"
	man, _ := json.Marshal(dbdump.Manifest{Engine: "mysql", Version: "8.0.40", Databases: []dbdump.DumpFile{
		{Name: "app.sql.gz", DB: "app", Bytes: 3, Tables: 2}, {Name: "loja.sql.gz", DB: "loja", Bytes: 4, Tables: 1}}})
	p := filepath.Join(dd, "principal", name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	f, _ := os.Create(p)
	h := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(f, h))
	tw := tar.NewWriter(gz)
	for n, body := range map[string]string{"bancos/manifest.json": string(man), "bancos/app.sql.gz": "APP", "bancos/loja.sql.gz": "LOJA"} {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	f.Close()
	cfg, _ := json.Marshal(netdest.Config{Type: netdest.TypeLocal})
	spec := &pb.JobSpec{JobId: 3, Name: "bancos", Kind: "database", CloudAccountId: 1, CloudFolder: "principal",
		Dest: &pb.DestSpec{Type: "local", Config: cfg, Folder: "principal", Keep: 3}, Db: &pb.DbSpec{Engine: "mysql", Mode: "docker", Container: "db1"}}

	bk := t.TempDir()
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: t.TempDir(), BackupDir: bk, DestDir: dd}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	act := &pb.AgentAction{Kind: "restore_db", JobId: 3, FileName: name, Sha256: hex.EncodeToString(h.Sum(nil)), Subdir: "restaurar-de-outros/job-3",
		Paths: []string{"loja"}, Target: "dumps-1", SourceJob: spec, DbTarget: &pb.DbTarget{Mode: "dump_dir"}}
	al := &actionLog{c: c, act: &pb.AgentAction{}}
	if err := c.restoreDB(context.Background(), act, al); err != nil {
		t.Fatal(err)
	}
	out := tree(t, filepath.Join(bk, "restores", "dumps-1"))
	if len(out) != 1 || out["loja.sql.gz"] != "LOJA" {
		t.Fatalf("dumps gravados: %v", out)
	}
	// a pasta não é reaproveitada; banco que não está no backup é recusado
	if err := c.restoreDB(context.Background(), act, al); err == nil {
		t.Fatal("pasta existente deveria ser recusada")
	}
	act.Target, act.Paths = "dumps-2", []string{"nao-tem"}
	if err := c.restoreDB(context.Background(), act, al); err == nil {
		t.Fatal("banco fora do backup deveria ser recusado")
	}
	// sem destino, noutro servidor: recusado (o banco do job é do servidor perdido)
	act.Paths, act.Targets, act.DbTarget = []string{"app"}, []string{"app"}, nil
	if err := c.restoreDB(context.Background(), act, al); err == nil {
		t.Fatal("outro servidor sem destino deveria ser recusado")
	}
}
