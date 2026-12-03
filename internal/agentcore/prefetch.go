package agentcore

// Leitura à frente (0.0.48): com muitos arquivos pequenos, o backup passava a maior parte do tempo esperando o disco,
// um arquivo por vez. Agora a varredura das pastas corre numa goroutine à parte e os arquivos pequenos são lidos à
// frente, vários ao mesmo tempo; o tar continua sendo escrito na mesma ordem de antes. Os arquivos grandes seguem lidos
// em fluxo, na hora de entrar no tar (uma leitura sequencial já é a forma mais rápida de lê-los).

import (
	"context"
	"io"
	"io/fs"
	"os"
	"sync"
)

const (
	prefetchMax     = 1 << 20 // arquivos de até 1 MiB são lidos à frente
	prefetchReaders = 16      // leituras simultâneas
	prefetchSlots   = 64      // arquivos lidos à frente esperando a vez (no máximo 64 MiB em memória)
)

// walkItem é um item salvável da varredura, na ordem em que entra no tar.
type walkItem struct {
	cur, logical, link string
	info               fs.FileInfo
	pre                *prefetched // conteúdo lido à frente (nil = ler na hora)
}

type prefetched struct {
	done    chan struct{}
	data    []byte
	openErr error // não abriu (sem permissão...): o item fica de fora, com aviso
	err     error // falhou no meio da leitura: interrompe o backup, como na leitura em fluxo
}

// prefetchWalk percorre as origens (walkSources) numa goroutine à parte e entrega cada item a visit, na ordem, com o
// conteúdo dos arquivos pequenos já lido. Os avisos da varredura entram em res no fim. inc != nil: os arquivos sem
// mudança (que não entram no backup) não são lidos.
func prefetchWalk(ctx context.Context, job FilesJob, hostRoot, backupDir, dest, prefix string, h Hooks, res *Result, inc *incPlan,
	visit func(*walkItem) error) error {
	wctx, cancel := context.WithCancel(ctx)
	items := make(chan *walkItem, 256)
	slots := make(chan struct{}, prefetchSlots)
	readers := make(chan struct{}, prefetchReaders)
	var wres Result
	var walkErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(items)
		walkErr = walkSources(wctx, job, hostRoot, backupDir, dest, prefix, "compactando", h, &wres, func(cur, logical string, info fs.FileInfo, link string) error {
			it := &walkItem{cur: cur, logical: logical, info: info, link: link}
			if info.Mode().IsRegular() && info.Size() <= prefetchMax && !(inc != nil && inc.unchanged(logical, metaOf(info))) {
				select {
				case slots <- struct{}{}:
				case <-wctx.Done():
					return ErrCanceled
				}
				it.pre = &prefetched{done: make(chan struct{})}
				go readAhead(cur, info.Size(), it.pre, readers)
			}
			select {
			case items <- it:
				return nil
			case <-wctx.Done():
				return ErrCanceled
			}
		})
	}()
	var err error
	for it := range items {
		if it.pre != nil {
			select {
			case <-it.pre.done:
			case <-ctx.Done():
				err = ErrCanceled
			}
			<-slots
		}
		if err == nil {
			err = visit(it)
		}
		if err != nil {
			break
		}
	}
	cancel()
	for range items { // libera a varredura, se ela ainda estiver mandando itens
	}
	wg.Wait()
	res.Warnings += wres.Warnings
	if err != nil {
		return err
	}
	if walkErr != nil && ctx.Err() != nil {
		return ErrCanceled
	}
	return walkErr
}

// readAhead lê um arquivo pequeno inteiro (até o tamanho visto na varredura, como a leitura em fluxo).
func readAhead(path string, size int64, p *prefetched, readers chan struct{}) {
	defer close(p.done)
	readers <- struct{}{}
	defer func() { <-readers }()
	f, err := os.Open(path)
	if err != nil {
		p.openErr = err
		return
	}
	defer f.Close()
	buf := make([]byte, size)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		p.err = err
		return
	}
	p.data = buf[:n]
}
