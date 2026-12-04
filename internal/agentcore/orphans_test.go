package agentcore

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// Os catálogos e o retrato de um job excluído saem do disco do agente 7 dias depois de ele sumir da lista do Server;
// antes disso, ou se o job voltar, ou enquanto ele estiver rodando, nada é apagado.
func TestFaxinaDosJobsExcluidos(t *testing.T) {
	dir := t.TempDir()
	st, _ := NewState(dir)
	c := New(Config{HostRoot: t.TempDir(), BackupDir: t.TempDir()}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	put := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{1, 2, 3} {
		put(filepath.Join(st.catalogDir(id), "srv_job_2026-11-30_10h-00m-00s.tar.gz.json.gz"))
	}
	put(st.snapshotPath(3))
	put(st.snapshotPath(4))
	put(filepath.Join(dir, "catalogs", "lixo", "a")) // nomes que não são de job: não são tocados
	exists := func(id int64) bool {
		_, e1 := os.Stat(st.catalogDir(id))
		_, e2 := os.Stat(st.snapshotPath(id))
		return e1 == nil || e2 == nil
	}
	jobs := func(ids ...int64) []*pb.JobSpec {
		var out []*pb.JobSpec
		for _, id := range ids {
			out = append(out, &pb.JobSpec{JobId: id, Name: "j", Kind: "files", Timezone: "UTC"})
		}
		return out
	}
	check := func(when string, want map[int64]bool) {
		t.Helper()
		for id, w := range want {
			if exists(id) != w {
				t.Fatalf("%s: job %d no disco = %v, esperado %v", when, id, !w, w)
			}
		}
	}

	// antes de o Server mandar a lista, nada é anotado nem apagado (a lista local não conta)
	now = now.Add(30 * 24 * time.Hour)
	c.Tick()
	check("sem lista do Server", map[int64]bool{1: true, 2: true, 3: true, 4: true})

	c.SyncJobs(jobs(1)) // 2, 3 e 4 sumiram da lista
	check("logo depois", map[int64]bool{1: true, 2: true, 3: true, 4: true})

	now = now.Add(6 * 24 * time.Hour)
	c.SyncJobs(jobs(1, 3)) // o 3 voltou (ex.: Server com o banco restaurado)
	c.Tick()
	check("6 dias", map[int64]bool{1: true, 2: true, 3: true, 4: true})

	now = now.Add(2 * 24 * time.Hour) // 8 dias: o 2 sai; o 4 está rodando e espera
	c.mu.Lock()
	c.busyJobs[4] = true
	c.mu.Unlock()
	c.Tick()
	check("8 dias", map[int64]bool{1: true, 2: false, 3: true, 4: true})
	if _, err := os.Stat(filepath.Join(dir, "catalogs", "lixo", "a")); err != nil {
		t.Fatal("pasta que não é de job foi apagada")
	}

	c.mu.Lock()
	delete(c.busyJobs, 4)
	c.mu.Unlock()
	now = now.Add(30 * time.Minute)
	c.Tick() // menos de 1 hora desde a última faxina: ainda não
	check("30 min depois", map[int64]bool{4: true})
	now = now.Add(31 * time.Minute)
	c.Tick()
	check("1 hora depois", map[int64]bool{1: true, 2: false, 3: true, 4: false})
	if _, err := os.Stat(st.orphansPath()); !os.IsNotExist(err) {
		t.Fatal("a lista de anotados deveria sumir quando não sobra nenhum")
	}

	// o 3, que voltou, só some 7 dias depois de sumir de novo
	c.SyncJobs(jobs(1))
	now = now.Add(7*24*time.Hour - time.Minute)
	c.SyncJobs(jobs(1))
	check("quase 7 dias", map[int64]bool{3: true})
	now = now.Add(time.Minute)
	c.SyncJobs(jobs(1))
	check("7 dias", map[int64]bool{1: true, 3: false})
}
