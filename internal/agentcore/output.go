package agentcore

// Para onde vai o .tar.gz gerado: um arquivo na pasta de backups do agente (padrão) ou, no modo "direto no storage",
// um envio em fluxo para um storage de rede/pasta local, sem arquivo intermediário no agente.

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/klauspost/compress/gzip"
)

type archiveOut interface {
	// begin escolhe um nome livre (<prefixo>-AAAAMMDD-HHMMSS.tar.gz) e começa a gravar.
	begin(prefix string, loc *time.Location, now time.Time, kind string) (name string, w io.Writer, err error)
	// commit encerra a gravação, confere o conteúdo e só então publica o arquivo com o nome final.
	commit(ctx context.Context, sha string, entries int64) error
	// abort desiste e não deixa nada pela metade.
	abort()
}

// archiveName monta o nome do arquivo (kind: bkname.KindFull, KindInc ou KindManual), avançando o horário enquanto o
// carimbo já estiver em uso por qualquer tipo (duas execuções no mesmo segundo não podem sobrescrever uma à outra, e a
// cadeia é ordenada pelo carimbo).
func archiveName(prefix string, loc *time.Location, now time.Time, kind string, exists func(string) bool) string {
	for i := 0; i < 120; i++ {
		t := now.In(loc)
		taken := false
		for _, k := range []string{bkname.KindFull, bkname.KindInc, bkname.KindManual} {
			if exists(bkname.NameKind(prefix, t, k)) {
				taken = true
				break
			}
		}
		if !taken {
			return bkname.NameKind(prefix, t, kind)
		}
		now = now.Add(time.Second)
	}
	return bkname.NameKind(prefix, now.In(loc), kind)
}

// ---------------------------------------------------------------- arquivo local

type localOut struct {
	dest, name, final, tmp string
	f                      *os.File
	blocks                 []Block // índice de blocos do arquivo gerado (conferência em paralelo)
}

func (o *localOut) begin(prefix string, loc *time.Location, now time.Time, kind string) (string, io.Writer, error) {
	o.name = archiveName(prefix, loc, now, kind, func(n string) bool {
		_, err := os.Lstat(filepath.Join(o.dest, n))
		return err == nil
	})
	o.final, o.tmp = filepath.Join(o.dest, o.name), filepath.Join(o.dest, "."+o.name+".tmp")
	f, err := os.OpenFile(o.tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return "", nil, err
	}
	o.f = f
	return o.name, f, nil
}

func (o *localOut) commit(ctx context.Context, sha string, entries int64) error {
	if err := o.f.Sync(); err != nil {
		o.abort()
		return err
	}
	if err := o.f.Close(); err != nil {
		_ = os.Remove(o.tmp)
		return err
	}
	if err := os.Rename(o.tmp, o.final); err != nil {
		_ = os.Remove(o.tmp)
		return err
	}
	verify := func() error { return VerifyArchive(ctx, o.final, sha, entries) }
	if len(o.blocks) > 0 {
		verify = func() error { return verifyBlocks(ctx, o.final, o.blocks, entries) }
	}
	if err := verify(); err != nil {
		_ = os.Remove(o.final)
		return fmt.Errorf("verificação falhou (arquivo removido): %w", err)
	}
	return nil
}

func (o *localOut) abort() {
	if o.f != nil {
		o.f.Close()
	}
	if o.tmp != "" {
		_ = os.Remove(o.tmp)
	}
}

// ---------------------------------------------------------------- direto no storage

// directOut grava o .tar.gz direto num storage. A conferência relê o arquivo do storage (SHA-256 e estrutura do tar,
// na conferência completa) antes de dar o nome final; a retenção do storage só roda depois disso.
type directOut struct {
	t      *netdest.Target
	u      *netdest.Upload
	job    netdest.Job // pasta, prefixo e retenção do storage
	result netdest.Result
}

func (o *directOut) begin(prefix string, loc *time.Location, now time.Time, kind string) (string, io.Writer, error) {
	name := archiveName(prefix, loc, now, kind, o.t.Exists)
	o.u = o.t.Create(name)
	o.job.Name, o.job.Prefix = name, prefix
	return name, o.u, nil
}

func (o *directOut) commit(ctx context.Context, sha string, entries int64) error {
	o.job.SHA256 = sha
	r, err := o.u.Finish(o.job, func(r io.Reader) error { return verifyTar(ctx, r, entries) })
	if err != nil {
		return err
	}
	o.result = r
	return nil
}

func (o *directOut) abort() {
	if o.u != nil {
		o.u.Abort()
	}
}

// ---------------------------------------------------------------- conferência

// verifyBlocks confere um .tar.gz local em paralelo, bloco a bloco (0.0.48): cada bloco é relido, comparado com o
// SHA-256 gravado na geração e descompactado, com todos os itens do tar lidos. Como os blocos cobrem o arquivo inteiro,
// sem buracos, conferir todos equivale a conferir o SHA-256 do arquivo.
func verifyBlocks(ctx context.Context, path string, blocks []Block, wantEntries int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	var pos int64
	for _, b := range blocks {
		if b.O != pos || b.E <= b.O {
			return errors.New("índice de blocos com buracos")
		}
		pos = b.E
	}
	if pos != st.Size() {
		return fmt.Errorf("o arquivo tem %d bytes, os blocos somam %d", st.Size(), pos)
	}
	MeterFrom(ctx).Phase(PhaseVerifying, filepath.Base(path), UnitBytes, st.Size())
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu      sync.Mutex
		first   error
		entries atomic.Int64
		next    atomic.Int64
		wg      sync.WaitGroup
	)
	for range min(Threads, len(blocks)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(blocks) || ctx.Err() != nil {
					return
				}
				n, err := verifyBlock(ctx, f, blocks[i])
				if err != nil {
					mu.Lock()
					if first == nil {
						first = fmt.Errorf("bloco %d de %d: %w", i+1, len(blocks), err)
					}
					mu.Unlock()
					cancel()
					return
				}
				entries.Add(n)
			}
		}()
	}
	wg.Wait()
	if first != nil {
		return first
	}
	if ctx.Err() != nil {
		return ErrCanceled
	}
	if wantEntries > 0 && entries.Load() != wantEntries {
		return fmt.Errorf("o tar tem %d itens, esperado %d", entries.Load(), wantEntries)
	}
	return nil
}

// verifyBlock relê um bloco: SHA-256 dos bytes comprimidos e os itens do tar (devolve quantos são).
func verifyBlock(ctx context.Context, f *os.File, b Block) (int64, error) {
	h := sha256.New()
	r := io.TeeReader(MeterFrom(ctx).Reader(io.NewSectionReader(f, b.O, b.E-b.O)), h)
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, err
	}
	gz.Multistream(false)
	tr := tar.NewReader(gz)
	var n int64
	for {
		if ctx.Err() != nil {
			return 0, ErrCanceled
		}
		_, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return 0, err
		}
		n++
	}
	if _, err := io.Copy(io.Discard, gz); err != nil { // fim do membro gzip: confere o CRC
		return 0, err
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return 0, err
	}
	if hex.EncodeToString(h.Sum(nil)) != b.H {
		return 0, errors.New("SHA-256 diferente do gravado")
	}
	return n, nil
}

// VerifyArchive confere um .tar.gz local: SHA-256 do arquivo e todos os itens do tar legíveis.
func VerifyArchive(ctx context.Context, path, wantSHA string, wantEntries int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		MeterFrom(ctx).Phase(PhaseVerifying, filepath.Base(path), UnitBytes, st.Size())
	}
	h := sha256.New()
	r := io.TeeReader(MeterFrom(ctx).Reader(f), h)
	if err := verifyTar(ctx, r, wantEntries); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, r); err != nil { // consome o resto (rodapé do gzip)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA {
		return fmt.Errorf("SHA-256 diferente do gravado (%s)", got[:12])
	}
	return nil
}

// verifyTar lê o gzip e todos os itens do tar (o conteúdo de cada um inclusive) e confere a quantidade.
func verifyTar(ctx context.Context, r io.Reader, wantEntries int64) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var n int64
	for {
		if ctx.Err() != nil {
			return ErrCanceled
		}
		_, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return err
		}
		n++
	}
	if _, err := io.Copy(io.Discard, gz); err != nil { // fim do gzip: confere o CRC
		return err
	}
	if wantEntries > 0 && n != wantEntries {
		return fmt.Errorf("o tar tem %d itens, esperado %d", n, wantEntries)
	}
	return nil
}
