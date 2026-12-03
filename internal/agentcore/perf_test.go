package agentcore

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// Medição de desempenho com uma massa real (CORUJA_PERF_SRC = pasta com as origens /logs, /midia e /docs). Não roda
// na suíte normal.
func TestDesempenhoVolume(t *testing.T) {
	src := os.Getenv("CORUJA_PERF_SRC")
	if src == "" {
		t.Skip("CORUJA_PERF_SRC não definido")
	}
	bk := os.Getenv("CORUJA_PERF_OUT")
	if bk == "" {
		bk = t.TempDir()
	}
	st, _ := NewState(t.TempDir())
	c := New(Config{HostRoot: src, BackupDir: bk}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var peak atomic.Uint64
	stop := make(chan struct{})
	go func() {
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peak.Load() {
				// CORUJA_PERF_HEAP: grava o perfil de memória a cada novo pico (10% acima do anterior)
				if hp := os.Getenv("CORUJA_PERF_HEAP"); hp != "" && float64(m.HeapInuse) > 1.1*float64(peak.Load()) {
					if f, err := os.Create(hp); err == nil {
						_ = pprof.Lookup("heap").WriteTo(f, 0)
						f.Close()
					}
				}
				peak.Store(m.HeapInuse)
			}
		}
	}()
	defer close(stop)
	spec := &pb.JobSpec{JobId: 1, Name: "perf", Kind: "files", Enabled: true, Timezone: "UTC", Paths: perfPaths(),
		DestSubdir: "perf", Keep: 3, BackupMode: ModeIncremental, FullWeekday: int32(time.Now().UTC().Weekday())}
	run := func(label string) {
		peak.Store(0)
		t0 := time.Now()
		var u0, s0 = cpuTimes()
		rr := c.execute(context.Background(), runReq{spec: spec, uid: fmt.Sprint(time.Now().UnixNano()), trigger: "manual"})
		u1, s1 := cpuTimes()
		d := time.Since(t0)
		fmt.Printf("\n=== %s: %s em %.1fs (CPU user %.1fs sys %.1fs), %s -> %s, pico de heap %s\n", label, rr.Status, d.Seconds(), u1-u0, s1-s0,
			HumanBytes(rr.BytesSource), HumanBytes(rr.BytesOutput), HumanBytes(int64(peak.Load())))
		prev := rr.Logs[0].UnixMs
		for _, l := range rr.Logs {
			fmt.Printf("  +%6.2fs %s\n", float64(l.UnixMs-prev)/1000, l.Text)
			prev = l.UnixMs
		}
	}
	run("full")
	run("incremental sem mudanças")
	for i := 0; i < 2000; i++ {
		d := i % 400
		p := filepath.Join(src, "docs", fmt.Sprintf("setor%d", d/20), fmt.Sprintf("pasta%d", d), fmt.Sprintf("doc%d.txt", i/400))
		now := time.Now()
		_ = os.Chtimes(p, now, now)
	}
	run("incremental com 2000 alterados")
	t0 := time.Now()
	names, _ := filepath.Glob(filepath.Join(bk, "perf", "*.tar.gz"))
	cat, err := st.LoadCatalog(1, filepath.Base(names[len(names)-1]))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("\ncatálogo: %d itens, carregado em %.2fs\n", cat.Files.Len(), time.Since(t0).Seconds())
	t0 = time.Now()
	dir := ""
	cat.Files.Range(func(p string, m fileMeta) bool { // a pasta de um arquivo qualquer
		if os.FileMode(m.Mode).IsRegular() {
			dir = filepath.Dir(p)
			return false
		}
		return true
	})
	file := ""
	cat.Files.Range(func(p string, m fileMeta) bool {
		if os.FileMode(m.Mode).IsRegular() && p > file { // o último em ordem: o pior caso da busca em fluxo
			file = p
		}
		return true
	})
	catCache = &catalogCache{items: map[string]*Snapshot{}}
	tv := time.Now()
	vs, _ := st.Versions(1, file)
	fmt.Printf("versões de um arquivo (%d catálogos, %d versões): %.2fs\n", len(names), len(vs), time.Since(tv).Seconds())
	t0 = time.Now()
	n := len(CatalogDir(cat, dir))
	fmt.Printf("listar uma pasta (%d itens): %.3fs; raiz: %d itens\n", n, time.Since(t0).Seconds(), len(CatalogDir(cat, "/")))
}

func cpuTimes() (float64, float64) {
	var ru syscallRusage
	getrusage(&ru)
	return ru.user, ru.sys
}

func perfPaths() []string {
	if p := os.Getenv("CORUJA_PERF_PATHS"); p != "" {
		return strings.Split(p, ",")
	}
	return []string{"/logs", "/midia", "/docs"}
}
