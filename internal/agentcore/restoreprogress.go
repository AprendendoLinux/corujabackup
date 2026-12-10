package agentcore

// Andamento das restaurações (0.0.65): as mesmas fases e a mesma barra dos backups. O Server informa o tamanho de cada
// arquivo da cadeia (act.Size, act.ChainSize), então buscar no storage e montar a lista têm percentual e estimativa.

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// sizeOf é o tamanho conhecido de um arquivo da cadeia (0 = desconhecido).
func sizeOf(act *pb.AgentAction, name string) int64 {
	if name == act.FileName && act.Size > 0 {
		return act.Size
	}
	for i, n := range act.Chain {
		if n == name && i < len(act.ChainSize) {
			return act.ChainSize[i]
		}
	}
	return 0
}

// chainTotal soma o tamanho conhecido dos arquivos (0 se algum for desconhecido).
func chainTotal(act *pb.AgentAction, names []string) int64 {
	var t int64
	for _, n := range names {
		s := sizeOf(act, n)
		if s <= 0 {
			return 0
		}
		t += s
	}
	return t
}

// watchFetch acompanha o arquivo sendo trazido do storage (gravado com um sufixo temporário) e informa o tamanho como
// andamento; stop encerra.
func watchFetch(ctx context.Context, m *Meter, dst string, base int64) (stop func()) {
	if m == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(700 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				for _, p := range []string{dst + ".baixando", dst + ".coruja-baixando", dst} {
					if st, err := os.Stat(p); err == nil {
						m.Set(base + st.Size())
						break
					}
				}
			}
		}
	}()
	return func() { close(done) }
}

// selectedBytes soma o tamanho dos arquivos escolhidos (para o percentual da gravação).
func selectedBytes(cat *Snapshot, groups map[int]map[string]bool) (bytes, items int64) {
	for _, want := range groups {
		for rel := range want {
			if m, ok := cat.Files.Get("/" + rel); ok {
				bytes += m.Size
				items++
			}
		}
	}
	return bytes, items
}

type readCloser struct {
	io.Reader
	c io.Closer
}

func (r readCloser) Close() error { return r.c.Close() }

// fileSize é o tamanho de um arquivo no disco (0 = não deu para ler).
func fileSize(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}
