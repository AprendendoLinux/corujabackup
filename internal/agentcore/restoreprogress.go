package agentcore

// Andamento das restaurações (0.0.65): as mesmas fases e a mesma barra dos backups. O Server informa o tamanho de cada
// arquivo da cadeia (act.Size, act.ChainSize), então buscar no storage e montar a lista têm percentual e estimativa.

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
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

// Andamento pela leitura do backup (0.0.69). Restaurar ou baixar itens de um .tar.gz é ler o arquivo (ou os trechos
// dele) até achar o que foi pedido: o tempo depende do que se lê, não do que se grava. Medindo só o que era gravado, a
// barra ficava em 0% enquanto o agente atravessava gigabytes do backup antes de achar a primeira pasta pedida.
type readingKey struct{}

// countReading faz a leitura seletiva (eachSelected) contar, no Meter, os bytes lidos do backup.
func countReading(ctx context.Context) context.Context {
	return context.WithValue(ctx, readingKey{}, true)
}

// readingMeter é o Meter da execução, se a leitura do backup deve ser contada (senão, nil: não conta nada).
func readingMeter(ctx context.Context) *Meter {
	if on, _ := ctx.Value(readingKey{}).(bool); on {
		return MeterFrom(ctx)
	}
	return nil
}

// readPlan é quanto será lido do backup para os itens escolhidos: os trechos indicados pelo catálogo, o arquivo inteiro
// (lido em fluxo, no pior caso até o fim) ou, num backup em pasta, só os arquivos escolhidos. 0 = desconhecido.
func readPlan(act *pb.AgentAction, cat *Snapshot, groups map[int]map[string]bool) int64 {
	var t int64
	for i, want := range groups {
		if i < 0 || i >= len(cat.Archives) {
			return 0
		}
		name := cat.Archives[i]
		switch rs, ok := rangesFor(cat, i, want); {
		case isDirBackup(name):
			for rel := range want {
				if m, ok := cat.Files.Get("/" + rel); ok {
					t += m.Size
				}
			}
		case ok:
			for _, r := range rs {
				t += r[len(r)-1].E - r[0].O
			}
		default:
			s := sizeOf(act, name)
			if s <= 0 {
				return 0
			}
			t += s
		}
	}
	return t
}

// restoredNote é o detalhe da barra durante a restauração: quanto já foi restaurado e o item da vez.
func restoredNote(items, total int, size int64, rel string) string {
	if items == 0 {
		return fmt.Sprintf("procurando no backup os %s item(ns) escolhidos", thousands(int64(total)))
	}
	return fmt.Sprintf("%s de %s itens restaurados (%s) · %s", thousands(int64(items)), thousands(int64(total)), HumanBytes(size), rel)
}

// thousands escreve um número com separador de milhar (88.817).
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}
