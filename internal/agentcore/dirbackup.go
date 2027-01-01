package agentcore

// Backup em pasta (0.0.29): em vez de um .tar.gz, cada execução vira uma pasta <job>-AAAAMMDD-HHMMSS com a árvore
// original, arquivo por arquivo, gravada direto no destino (a pasta local do agente ou um storage de rede). Só vale fora
// da nuvem.
//   - A pasta é gravada com nome provisório (<nome>.coruja-part) e só ganha o nome final no fim, com tudo conferido:
//     uma execução que falha ou é cancelada não deixa nada que pareça um backup.
//   - Cada arquivo tem o SHA-256 calculado na leitura da origem e é conferido depois de gravado (relido, na conferência
//     completa do storage; senão, pelo tamanho).
//   - O catálogo (.coruja-catalogo.json.gz, na raiz da pasta) guarda de cada item o SHA-256, permissões, dono, data e
//     o destino dos links simbólicos, que SMB e FTP não guardam. A restauração pelo Coruja reaplica tudo.
//   - Incremental: o que não mudou desde a pasta anterior vira um link físico para o arquivo de lá, onde o storage
//     permite (pasta local, NFS, SFTP). Cada pasta continua completa por si: dá para abrir qualquer uma, e apagar uma
//     antiga não estraga as outras. Sem links físicos (SMB, FTP), cada pasta é uma cópia completa.

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/diskspace"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/klauspost/compress/gzip"
)

const (
	FormatTar   = "tar"
	FormatDir   = "dir"
	dirManifest = ".coruja-catalogo.json.gz"
)

// isDirBackup diz se o nome é de um backup em pasta.
func isDirBackup(name string) bool { return bkname.IsDir(name) }

// dirTarget é onde gravar um backup em pasta.
type dirTarget struct {
	t        *netdest.Target
	dest     string // caminho real da pasta local (job sem storage); "" num storage
	keep     int    // retenção no storage (no local, quem aplica é o executor, depois do fim)
	keepDays int
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// RunDir grava o backup como uma pasta com os arquivos abertos (veja o começo do arquivo).
func RunDir(ctx context.Context, job FilesJob, dt dirTarget, hostRoot, backupDir string, loc *time.Location, now time.Time, h Hooks) (Result, error) {
	h = h.trackGone()
	defer h.logGone() // antes do "concluído": o resumo dos arquivos apagados durante o backup
	var res Result
	m := MeterFrom(ctx)
	t := dt.t
	conn, folder := t.Conn(), t.Folder()
	prefix := job.prefix()
	// 0.0.72: a pasta provisória de uma execução interrompida (o agente foi reiniciado, a máquina caiu) é retomada, em vez
	// de apagada: o que já está lá e não mudou na origem desde o início daquela execução é aproveitado
	resumeFrom, resumeAt := t.ResumablePart(prefix, loc)
	for _, d := range t.SweepParts(prefix, resumeFrom) {
		h.log("info", "pasta provisória de uma execução interrompida apagada: %s", d)
	}
	// o carimbo não repete nem com os .tar.gz do job (de quando o formato era outro)
	name := ""
	for i, stamp := 0, now; i < 120; i, stamp = i+1, stamp.Add(time.Second) {
		name = bkname.DirName(prefix, stamp.In(loc))
		free := true
		for _, n := range bkname.Taken(prefix, stamp.In(loc)) {
			if t.ExistsDir(n) || t.Exists(n) {
				free = false
				break
			}
		}
		if free {
			break
		}
	}
	part := name + netdest.PartSuffix
	root := path.Join(folder, part)
	resumed := false
	if resumeFrom != "" {
		// a pasta continua com o nome dela até o fim (0.0.75): o carimbo do nome é o início da execução que começou a
		// gravá-la, a referência da regra "não mudou na origem desde então". Renomeá-la para o carimbo desta execução
		// faria uma terceira tentativa aceitar arquivos gravados antes de uma mudança na origem.
		part, root = resumeFrom, path.Join(folder, resumeFrom)
		resumed = true
		h.log("info", "continuando a execução interrompida de %s: o que já está no storage e não mudou na origem desde então é aproveitado (o SHA-256 relido do storage), e só o resto é gravado",
			resumeAt.Format("02/01/2006 15:04:05"))
	}
	if err := conn.MkdirAll(root); err != nil {
		return res, fmt.Errorf("não foi possível criar a pasta no destino: %w", err)
	}
	if ch, ok := conn.(netdest.Chmoder); ok {
		_ = ch.Chmod(root, 0o700) // os arquivos ficam abertos: a pasta da execução, só para o dono
	}
	done := false
	var kept int64 // bytes já gravados nesta pasta (aproveitados de uma execução interrompida)
	var written int64
	defer func() {
		if done {
			return
		}
		cause := context.Cause(ctx)
		switch {
		case errors.Is(cause, ErrUserCancelKeep):
			// cancelado no painel com "manter o que já foi copiado" (0.0.98): fica, qualquer que seja o tamanho
			h.log("info", "a pasta provisória fica no storage, como pedido (%s já gravados): a próxima execução continua daqui, sem copiar tudo de novo", HumanBytes(written+kept))
			return
		case !errors.Is(cause, ErrUserCancel) && written+kept >= keepPartMin:
			// falha ou parada do agente com bastante coisa gravada: a pasta fica para a próxima execução continuar daqui.
			// Até a 0.0.73, parar o agente (SIGTERM) contava como cancelamento e a apagava.
			h.log("info", "a pasta provisória fica no storage (%s já gravados): a próxima execução continua daqui, sem começar do zero", HumanBytes(written+kept))
			return
		}
		if err := t.RemoveTree(part); err != nil {
			h.log("warn", "não foi possível apagar a pasta provisória %s: %v", part, err)
		} else if errors.Is(cause, ErrUserCancel) {
			h.log("info", "a pasta provisória deste backup foi apagada do storage, como pedido (%s gravados)", HumanBytes(written+kept))
		}
	}()

	// incremental: links físicos para a pasta anterior (se o storage permite e ela ainda está lá)
	inc := job.inc
	linker, canLink := conn.(netdest.Linker)
	var base *Snapshot
	if inc != nil && inc.base != nil {
		switch {
		case !isDirBackup(inc.base.Last):
			h.log("info", "o backup anterior não é uma pasta: esta começa completa")
		case !canLink:
			h.log("info", "este storage (%s) não tem links físicos: cada pasta é uma cópia completa", t.Type())
		case !t.ExistsDir(inc.base.Last):
			h.log("warn", "a pasta anterior (%s) não está mais no destino: esta começa completa", inc.base.Last)
		default:
			base = inc.base
			h.log("info", "o que não mudou desde %s vira link físico para o arquivo de lá (sem ocupar espaço de novo)", base.Last)
		}
		if base == nil {
			inc.base = nil // sem links, é um full (o dia do full passa a ser hoje)
		}
	}
	next := &Snapshot{Version: snapshotVersion, Files: newFileIndex(), Chain: name, Last: name, Archives: []string{name}}
	if base != nil {
		next.Chain = base.Chain
	}

	attrs, _ := conn.(netdest.AttrSetter)
	symlinks, _ := conn.(netdest.Symlinker)
	full := t.FullVerify()
	var (
		mu                                 sync.Mutex
		linked, copied                     int
		linkWarned, slInfoned, pipeInfoned bool
		reused, recopied                   int
		metaLinked                         int                 // só com permissões/dono alterados, conteúdo conferido (0.0.99)
		changed                            = map[string]bool{} // gravados, mas mudaram durante a leitura (fora do catálogo)
	)
	warn := func(f string, a ...any) {
		h.log("warn", f, a...)
		mu.Lock()
		res.Warnings++
		mu.Unlock()
	}
	type item struct {
		cur, logical, rel string
		meta              fileMeta
		link              bool
		keep, stale       bool   // retomada: já está no destino e serve / está lá mas precisa ser regravado
		check             string // 0.0.99: só os metadados mudaram; vira link se o conteúdo tiver este SHA-256
	}
	put := func(ctx context.Context, it item) error {
		dst := path.Join(root, it.rel)
		if it.keep {
			ok, err := keepResumed(ctx, conn, dst, it.cur, it.meta, baseHashIf(it.link, base, it.logical), full)
			if err != nil && ctx.Err() != nil {
				return ErrCanceled
			}
			if ok != "" {
				it.meta.H = ok
				mu.Lock()
				next.Files.Set(it.logical, it.meta)
				kept += it.meta.Size
				reused++
				m.Add(it.meta.Size)
				res.Files++
				if !it.link {
					res.BytesSource += it.meta.Size
				}
				mu.Unlock()
				return nil
			}
			it.stale = true
		}
		if it.stale {
			_ = conn.Remove(path.Dir(dst), path.Base(dst))
			mu.Lock()
			recopied++
			mu.Unlock()
		}
		rechecked := false
		if it.check != "" && !it.link {
			// só as permissões ou o dono mudaram (chmod/chown): a origem é lida aqui mesmo, e com o conteúdo igual ao do
			// backup anterior o arquivo vira link físico, sem gravar nada no storage. O catálogo fica com os metadados novos.
			ok, err := sameContent(ctx, it.cur, it.meta.Size, it.check)
			if err != nil && ctx.Err() != nil {
				return ErrCanceled
			}
			it.link, rechecked = ok, ok
		}
		if it.link {
			err := linker.Link(path.Join(folder, base.Last, it.rel), dst)
			if err == nil {
				old, _ := base.Files.Get(it.logical)
				it.meta.H = old.H
				mu.Lock()
				next.Files.Set(it.logical, it.meta)
				linked++
				if rechecked {
					metaLinked++
				}
				m.Add(it.meta.Size)
				res.Files++
				mu.Unlock()
				return nil
			}
			if ctx.Err() != nil {
				return ErrCanceled
			}
			mu.Lock()
			first := !linkWarned
			linkWarned = true
			mu.Unlock()
			if first {
				h.log("warn", "o link físico falhou (%s: %v): os arquivos sem link são copiados", it.logical, err)
			}
		}
		src, err := os.Open(it.cur)
		if err != nil {
			if h.readFailed(it.logical, err) {
				mu.Lock()
				res.Warnings++
				mu.Unlock()
			}
			return nil
		}
		defer src.Close()
		hs := sha256.New()
		cr := &countReader{r: m.Reader(ctxRd(ctx, src))}
		if err := conn.Write(ctx, path.Dir(dst), path.Base(dst), io.TeeReader(cr, hs)); err != nil {
			if ctx.Err() != nil {
				return ErrCanceled
			}
			return fmt.Errorf("falha ao gravar %s no destino: %w", it.logical, err)
		}
		sum := hex.EncodeToString(hs.Sum(nil))
		if err := verifyRemote(ctx, conn, path.Dir(dst), path.Base(dst), cr.n, sum, full); err != nil {
			if ctx.Err() != nil {
				return ErrCanceled
			}
			return fmt.Errorf("%s não confere no destino: %w", it.logical, err)
		}
		if attrs != nil {
			attrs.SetAttrs(dst, fs.FileMode(it.meta.Mode), it.meta.U, it.meta.G, time.Unix(0, it.meta.MTime))
		}
		mu.Lock()
		defer mu.Unlock()
		written += cr.n
		copied++
		res.BytesSource += cr.n
		res.Files++
		if cr.n != it.meta.Size {
			h.log("warn", "arquivo mudou durante o backup: %s", it.logical)
			res.Warnings++
			changed[it.logical] = true
		} else {
			it.meta.H = sum
			next.Files.Set(it.logical, it.meta) // só entra no catálogo o que foi lido por inteiro
		}
		return nil
	}

	// FTP e SMB: tudo pela mesma conexão, um arquivo por vez; nos outros, alguns ao mesmo tempo
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	var firstErr error
	setErr := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
			stop()
		}
		mu.Unlock()
	}
	var work chan item
	var wg sync.WaitGroup
	if n := t.Parallel(); n > 1 {
		work = make(chan item, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			// o canal vai como parâmetro: finish() zera a variável, e um worker que começasse depois disso leria nil
			go func(work chan item) {
				defer wg.Done()
				for it := range work {
					if wctx.Err() == nil {
						if err := put(wctx, it); err != nil {
							setErr(err)
						}
					}
				}
			}(work)
		}
	}
	finish := func() {
		if work != nil {
			close(work)
			work = nil
			wg.Wait()
		}
	}
	defer finish()

	// retomada: os tamanhos do que já está no destino, por pasta (lidos uma vez, na ordem do percurso)
	remote := map[string]map[string]int64{}
	remoteSize := func(rel string) (int64, bool) {
		d := path.Dir(rel)
		m, ok := remote[d]
		if !ok {
			if len(remote) > 256 {
				remote = map[string]map[string]int64{}
			}
			m = map[string]int64{}
			if fs, err := conn.List(path.Join(root, d)); err == nil {
				for _, f := range fs {
					m[f.Name] = f.Size
				}
			}
			remote[d] = m
		}
		n, ok := m[path.Base(rel)]
		return n, ok
	}
	made := map[string]bool{"": true}
	ensureDir := func(rel string) error {
		if rel == "." || made[rel] {
			return nil
		}
		if err := conn.MkdirAll(path.Join(root, rel)); err != nil {
			return fmt.Errorf("não foi possível criar a pasta %s no destino: %w", rel, err)
		}
		for d := rel; d != "." && d != ""; d = path.Dir(d) {
			made[d] = true
		}
		return nil
	}
	type dirAttr struct {
		rel  string
		meta fileMeta
	}
	var dirs []dirAttr
	var entries int64
	last := time.Now()
	// andamento em bytes (0.0.73; antes, por item: com arquivos de tamanhos muito diferentes, o percentual e o tempo que
	// falta ficavam longe da realidade): o copiado conta enquanto é gravado, o aproveitado e o ligado contam inteiros. O
	// total vem da medição em paralelo.
	m.Phase(PhaseCopyFiles, "", UnitBytes, 0)
	mctx, stopMeasure := context.WithCancel(wctx)
	measured := make(chan struct{})
	go func() {
		measureSources(mctx, m, PhaseCopyFiles, UnitBytes, job, hostRoot, backupDir, dt.dest, prefix)
		close(measured)
	}()
	defer func() { stopMeasure(); <-measured }()
	walkErr := walkSources(wctx, job, hostRoot, backupDir, dt.dest, prefix, "copiando", h, &res, func(cur, logical string, info fs.FileInfo, link string) error {
		if err := wctx.Err(); err != nil {
			return ErrCanceled
		}
		m.Note(logical)
		rel := strings.TrimPrefix(logical, "/")
		mode := info.Mode()
		meta := metaOf(info)
		if sys := sysOf(info); sys.Owner {
			meta.U, meta.G = sys.Uid, sys.Gid
		}
		record := func() {
			mu.Lock()
			next.Files.Set(logical, meta)
			mu.Unlock()
		}
		switch {
		case mode.IsDir():
			if err := ensureDir(rel); err != nil {
				return err
			}
			if rel != "" {
				dirs = append(dirs, dirAttr{rel, meta})
			}
			record()
			mu.Lock()
			res.Files++
			mu.Unlock()
		case mode&fs.ModeSymlink != 0:
			if err := ensureDir(path.Dir(rel)); err != nil {
				return err
			}
			meta.L = link
			if symlinks != nil {
				dst := path.Join(root, rel)
				if resumed {
					_ = conn.Remove(path.Dir(dst), path.Base(dst)) // o da execução interrompida, se houver
				}
				if err := symlinks.Symlink(dst, link); err != nil {
					warn("link simbólico não criado no destino (%s): %v", logical, err)
				} else if attrs != nil {
					attrs.SetAttrs(dst, mode, meta.U, meta.G, info.ModTime())
				}
			} else if !slInfoned {
				slInfoned = true
				h.log("info", "este storage não guarda links simbólicos: eles ficam no catálogo, e a restauração pelo Coruja os recria")
			}
			record()
		case mode&fs.ModeNamedPipe != 0:
			// pipe (fifo): não tem conteúdo; fica no catálogo, e a restauração pelo Coruja o recria com dono e permissões
			if !pipeInfoned {
				pipeInfoned = true
				h.log("info", "pipes (fifo) ficam no catálogo, sem conteúdo: a restauração pelo Coruja os recria")
			}
			record()
		default:
			if err := ensureDir(path.Dir(rel)); err != nil {
				return err
			}
			it := item{cur: cur, logical: logical, rel: rel, meta: meta}
			if base != nil && inc.unchanged(logical, meta) && baseHash(base, logical) != "" {
				it.link = true
				inc.same++
			} else if inc != nil {
				if base != nil && inc.metaOnly(logical, meta) {
					it.check = baseHash(base, logical)
				}
				inc.reads++
			}
			if resumed {
				if n, ok := remoteSize(rel); ok {
					// a origem não mudou desde o início da execução interrompida (nem o conteúdo, nem o inode): o que foi
					// gravado lá é o de agora; o tamanho igual mostra que a gravação terminou
					since := resumeAt.UnixNano()
					it.keep = n == meta.Size && meta.MTime < since && (meta.CTime == 0 || meta.CTime < since)
					it.stale = !it.keep
				}
			}
			if work == nil {
				if err := put(wctx, it); err != nil {
					return err
				}
			} else {
				select {
				case work <- it:
				case <-wctx.Done():
					return ErrCanceled
				}
			}
		}
		entries++
		if h.Progress != nil && time.Since(last) > 2*time.Second {
			last = time.Now()
			mu.Lock()
			r := res
			r.BytesOutput, r.OutputName = written+kept, name
			mu.Unlock()
			h.Progress(r)
		}
		return nil
	})
	stopMeasure()
	<-measured
	finish()
	switch {
	case ctx.Err() != nil:
		return res, ErrCanceled
	case firstErr != nil:
		return res, firstErr
	case walkErr != nil:
		return res, walkErr
	case entries == 0:
		return res, errors.New("nada foi salvo: nenhuma das origens existe ou todas foram excluídas")
	}

	if resumed {
		n := pruneResumed(conn, root, next, changed, sourceAncestors(job.Paths))
		h.log("info", "retomada: %d arquivo(s) aproveitado(s) da execução interrompida (%s, conferidos pelo SHA-256), %d regravado(s) porque mudaram ou ficaram pela metade, %d item(ns) que não existem mais na origem retirado(s)",
			reused, HumanBytes(kept), recopied, n)
	}

	// pastas: dono, permissões e data originais por último (gravar dentro delas mudaria a data), das mais fundas
	if attrs != nil {
		sort.Slice(dirs, func(i, j int) bool { return dirs[i].rel > dirs[j].rel })
		for _, d := range dirs {
			attrs.SetAttrs(path.Join(root, d.rel), fs.FileMode(d.meta.Mode), d.meta.U, d.meta.G, time.Unix(0, d.meta.MTime))
		}
	}
	// o catálogo vai junto, na raiz da pasta: com ele, qualquer agente restaura esta pasta (inclusive o que o storage
	// não guarda: dono, permissões, links simbólicos)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := writeSnapshotJSON(zw, next); err != nil { // JSON, como sempre: qualquer agente lê
		return res, err
	}
	if err := zw.Close(); err != nil {
		return res, err
	}
	sum := sha256.Sum256(buf.Bytes())
	res.SHA256 = hex.EncodeToString(sum[:])
	if err := conn.Write(ctx, root, dirManifest, bytes.NewReader(buf.Bytes())); err != nil {
		return res, fmt.Errorf("falha ao gravar o catálogo no destino: %w", err)
	}
	if err := verifyRemote(ctx, conn, root, dirManifest, int64(buf.Len()), res.SHA256, full); err != nil {
		return res, fmt.Errorf("o catálogo não confere no destino: %w", err)
	}
	if err := conn.Rename(folder, part, name); err != nil {
		return res, fmt.Errorf("não foi possível dar o nome final à pasta: %w", err)
	}
	done = true
	if base != nil && linked == 0 && copied > 0 { // nenhum link físico deu certo: na prática, uma cópia completa
		base, inc.base = nil, nil
	}
	if inc != nil {
		res.Kind = inc.kind()
		if base != nil {
			h.log("info", "incremental sobre %s: %d arquivo(s) novo(s) ou alterado(s) copiado(s), %d sem mudança por link físico", base.Last, copied, linked)
			if metaLinked > 0 {
				h.log("info", "%d desses arquivos tiveram só as permissões ou o dono alterados (chmod/chown): o conteúdo foi conferido pelo SHA-256 na origem e é o mesmo do backup anterior, então eles também viraram link físico; as permissões e o dono novos ficam no catálogo, para a restauração", metaLinked)
			}
		}
	}
	res.OutputName, res.Prefix, res.Snapshot = name, prefix, next
	res.BytesOutput = written + kept + int64(buf.Len())
	h.log("info", "pasta gravada: %s (%d itens; %s copiados)", name, entries, HumanBytes(written))
	verified := "sha256"
	if full {
		h.log("info", "verificação ok: cada arquivo copiado foi relido do destino e confere com o SHA-256 da origem")
	} else {
		verified = netdest.VerifySize
		h.log("info", "conferido no storage pelo tamanho de cada arquivo (conferência rápida)")
	}
	if dt.dest != "" {
		res.OutputPath, res.DestDir = filepath.Join(dt.dest, name), dt.dest
		return res, nil
	}
	res.Stored = &netdest.Result{Path: path.Join(folder, name), Hash: res.SHA256, VerifiedBy: verified,
		Retention: t.Retain(prefix, dt.keep, dt.keepDays, now.UTC(), name)}
	return res, nil
}

// verifyRemote confere um arquivo gravado: relido inteiro (SHA-256) ou só o tamanho.
// ErrUserCancel é a causa do cancelamento pedido no painel (o agente encerrando cancela sem ela).
var ErrUserCancel = errors.New("cancelado pelo usuário")

// ErrUserCancelKeep é o cancelamento pedido no painel com "manter o que já foi copiado" (0.0.98); errors.Is com
// ErrUserCancel também vale.
var ErrUserCancelKeep = fmt.Errorf("%w (manter o que já foi copiado)", ErrUserCancel)

// keepPartMin: a partir de quanto já gravado a pasta de uma execução que falhou fica para a próxima continuar (0.0.72).
var keepPartMin int64 = 1 << 30

// baseHashIf é o SHA-256 do arquivo no backup anterior quando ele não mudou desde lá (link físico): sem precisar relê-lo.
func baseHashIf(unchanged bool, base *Snapshot, logical string) string {
	if !unchanged || base == nil {
		return ""
	}
	return baseHash(base, logical)
}

// keepResumed confere um arquivo que já está no destino (de uma execução interrompida) e devolve o SHA-256 dele, ou ""
// se não servir. Quem chega aqui já passou pela regra do incremental (mesmo tamanho; origem sem mudança desde o início
// da interrompida). Com a conferência completa, o arquivo é relido do destino e o SHA-256 sai dele, sem reler a origem
// (0.0.74: a origem pode ser bem mais lenta, como um disco iSCSI de 5 MB/s com o NFS a 100 MB/s); se há o SHA-256 do
// backup anterior (sum), tem de bater com ele. Na conferência pelo tamanho, o SHA-256 vem do anterior ou da origem.
func keepResumed(ctx context.Context, conn netdest.Conn, dst, cur string, meta fileMeta, sum string, full bool) (string, error) {
	if full {
		rc, err := conn.Open(ctx, path.Dir(dst), path.Base(dst))
		if err != nil {
			return "", err
		}
		hs := sha256.New()
		n, err := io.Copy(hs, ctxRd(ctx, rc))
		rc.Close()
		if err != nil || n != meta.Size {
			return "", err
		}
		got := hex.EncodeToString(hs.Sum(nil))
		if sum != "" && got != sum {
			return "", nil
		}
		return got, nil
	}
	if sum == "" {
		f, err := os.Open(cur)
		if err != nil {
			return "", err
		}
		hs := sha256.New()
		n, err := io.Copy(hs, ctxRd(ctx, f))
		f.Close()
		if err != nil || n != meta.Size {
			return "", err
		}
		sum = hex.EncodeToString(hs.Sum(nil))
	}
	return sum, nil
}

// pruneResumed retira da pasta retomada o que não existe mais na origem (nem no catálogo novo), para a pasta aberta ficar
// igual à origem. Devolve quantos itens saíram.
//
// As pastas acima das origens (/mnt de /mnt/dados) não estão no catálogo, mas guardam o backup: até a 0.0.75 elas eram
// tomadas por "não existem mais na origem" e apagadas inteiras, levando junto tudo o que fora salvo dentro (0.0.76).
// Por segurança, uma pasta só é apagada inteira se nada do catálogo novo estiver dentro dela.
func pruneResumed(conn netdest.Conn, root string, next *Snapshot, keep map[string]bool, above map[string]bool) int {
	n := 0
	var walk func(rel string)
	walk = func(rel string) {
		dir := path.Join(root, rel)
		if fs, err := conn.List(dir); err == nil {
			for _, f := range fs {
				if rel == "" && f.Name == dirManifest {
					continue
				}
				logical := "/" + path.Join(rel, f.Name)
				if _, ok := next.Files.Get(logical); !ok && !keep[logical] && conn.Remove(dir, f.Name) == nil {
					n++
				}
			}
		}
		if ds, err := conn.Dirs(dir); err == nil {
			for _, d := range ds {
				logical := "/" + path.Join(rel, d)
				if _, ok := next.Files.Get(logical); !ok && !above[logical] {
					if conn.RemoveAll(path.Join(dir, d)) == nil {
						n++
					}
					continue
				}
				walk(path.Join(rel, d))
			}
		}
	}
	walk("")
	return n
}

// sourceAncestors devolve as pastas acima de cada origem do job ("/mnt/dados" → "/mnt"), sem a raiz.
func sourceAncestors(paths []string) map[string]bool {
	m := map[string]bool{}
	for _, p := range paths {
		for d := path.Dir(path.Clean("/" + p)); d != "/" && d != "."; d = path.Dir(d) {
			m[d] = true
		}
	}
	return m
}

func verifyRemote(ctx context.Context, conn netdest.Conn, dir, name string, n int64, sum string, full bool) error {
	if !full {
		size, err := conn.Size(dir, name)
		if err != nil {
			return err
		}
		if size != n {
			return fmt.Errorf("o destino guardou %d bytes, esperado %d", size, n)
		}
		return nil
	}
	rc, err := conn.Open(ctx, dir, name)
	if err != nil {
		return err
	}
	hs := sha256.New()
	m, err := io.Copy(hs, ctxRd(ctx, rc))
	if cerr := rc.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if m != n || hex.EncodeToString(hs.Sum(nil)) != sum {
		return errors.New("o conteúdo relido do destino é diferente do gravado")
	}
	return nil
}

// runDirJob abre o destino de um job em pasta (o storage ou a pasta local do agente) e grava o backup nele.
func (c *Core) runDirJob(ctx context.Context, spec *pb.JobSpec, job FilesJob, loc *time.Location, started time.Time, h Hooks) (Result, error) {
	dt := dirTarget{}
	switch d := spec.Dest; {
	case d != nil:
		cfg, err := destConfig(d)
		if err != nil {
			return Result{}, err
		}
		h.log("info", "gravando a pasta direto no storage %s (%s), sem cópia no agente", cfg.Type, cfg.Label())
		if dt.t, err = netdest.OpenTarget(ctx, cfg, c.destEnv(), d.Folder); err != nil {
			return Result{}, err
		}
		dt.keep, dt.keepDays = int(d.Keep), int(d.KeepDays)
	case spec.CloudAccountId != 0:
		return Result{}, errors.New("o backup em pasta só vale para storages de rede e pasta local (nas nuvens, use o formato .tar.gz)")
	default:
		dest, err := c.localDir(job.Subdir)
		if err != nil {
			return Result{}, err
		}
		if strings.HasPrefix(job.Subdir, "/") {
			h.log("info", "pasta do backup local: %s", ShowPath(job.Subdir))
		}
		if dt.t, err = netdest.LocalTarget(dest); err != nil {
			return Result{}, err
		}
		if u, err := diskspace.Of(dest); err == nil {
			h.log("info", "espaço livre no destino: %s", HumanBytes(u.Free))
		}
		dt.dest = dest
	}
	defer dt.t.Close()
	job.DestPath, job.Artifacts, job.OwnDirs = dt.dest, c.artifactDirs(), c.ownDirs()
	base, release := c.sourceBase(ctx, job.Paths, h) // Windows: cópia de sombra das unidades (VSS)
	defer release()
	return RunDir(ctx, job, dt, base, c.cfg.BackupDir, loc, started, h)
}

// ---------------------------------------------------------------- leitura (restauração e download)

// dirSource lê os arquivos de um backup em pasta: da pasta local do agente ou do storage do job.
type dirSource struct {
	open  func(ctx context.Context, rel string) (io.ReadCloser, error)
	close func()
	where string
}

func (c *Core) openDirBackup(ctx context.Context, act *pb.AgentAction, name string) (*dirSource, error) {
	if !isDirBackup(name) {
		return nil, errors.New("nome de backup inválido")
	}
	spec, foreign := c.specOf(act)
	if foreign && spec.Dest == nil {
		return nil, errors.New("este backup em pasta não está num storage de rede: só o servidor de origem tem os arquivos")
	}
	if spec != nil && spec.Dest != nil {
		cfg, err := destConfig(spec.Dest)
		if err != nil {
			return nil, err
		}
		folder, err := netdest.CleanPath(spec.Dest.Folder)
		if err != nil {
			return nil, err
		}
		conn, _, err := netdest.Dial(ctx, cfg, c.destEnv())
		if err != nil {
			return nil, fmt.Errorf("não foi possível conectar ao storage: %w", err)
		}
		top := path.Join(folder, name)
		return &dirSource{where: "storage", close: func() { conn.Close() }, open: func(ctx context.Context, rel string) (io.ReadCloser, error) {
			return conn.Open(ctx, path.Join(top, path.Dir(rel)), path.Base(rel))
		}}, nil
	}
	dir, err := c.localDir(act.Subdir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(filepath.Join(dir, name)) // nada lido de dentro da pasta escapa dela, nem por link simbólico
	if err != nil {
		return nil, fmt.Errorf("a pasta do backup %s não está mais neste agente (a retenção pode tê-la removido)", name)
	}
	return &dirSource{where: "agente", close: func() { r.Close() }, open: func(_ context.Context, rel string) (io.ReadCloser, error) {
		return r.Open(rel)
	}}, nil
}

// dirHeader descreve um item do catálogo como um item de tar (a restauração e o download tratam os dois formatos igual).
func dirHeader(rel string, m fileMeta) *tar.Header {
	mode := fs.FileMode(m.Mode)
	h := &tar.Header{Name: rel, Mode: int64(mode.Perm()), Uid: m.U, Gid: m.G, ModTime: time.Unix(0, m.MTime), Size: m.Size, Typeflag: tar.TypeReg}
	switch {
	case mode.IsDir():
		h.Typeflag, h.Size = tar.TypeDir, 0
	case mode&fs.ModeSymlink != 0:
		h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, m.L, 0
	case mode&fs.ModeNamedPipe != 0:
		h.Typeflag, h.Size = tar.TypeFifo, 0
	}
	return h
}

// eachFromDir chama fn para cada item escolhido de um backup em pasta, conferindo o conteúdo de cada arquivo pelo
// SHA-256 do catálogo antes de entregá-lo (nada adulterado chega a ser gravado).
func (c *Core) eachFromDir(ctx context.Context, act *pb.AgentAction, al *actionLog, cat *Snapshot, name string, want map[string]bool,
	fn func(h *tar.Header, r io.Reader, rel string) error) error {
	src, err := c.openDirBackup(ctx, act, name)
	if err != nil {
		return err
	}
	defer src.close()
	rels := make([]string, 0, len(want))
	for rel := range want {
		if rel != "" {
			rels = append(rels, rel)
		}
	}
	sort.Strings(rels) // as pastas antes do que há dentro delas
	al.logf("info", "lendo %d item(ns) da pasta %s (%s)", len(rels), name, src.where)
	for _, rel := range rels {
		m, ok := cat.Files.Get("/" + rel)
		if !ok {
			return fmt.Errorf("%s não está no catálogo", rel)
		}
		h := dirHeader(rel, m)
		if h.Typeflag != tar.TypeReg {
			if err := fn(h, bytes.NewReader(nil), rel); err != nil {
				return err
			}
			continue
		}
		if m.H == "" {
			return fmt.Errorf("%s: o catálogo não tem o SHA-256 do arquivo", rel)
		}
		rc, err := src.open(ctx, rel)
		if err != nil {
			return fmt.Errorf("%s: não foi possível ler da pasta do backup: %w", rel, err)
		}
		vb := newVerifiedBlocks(ctxRd(ctx, readingMeter(ctx).Reader(rc)), blockRange{{O: 0, E: m.Size, H: m.H}}, c.cfg.BackupDir)
		err = fn(h, vb, rel)
		vb.Close()
		rc.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
	}
	return nil
}

// catalogFromDir lê o catálogo gravado dentro da pasta do backup (o agente perdeu o dele: reinstalado, por exemplo).
func (c *Core) catalogFromDir(ctx context.Context, act *pb.AgentAction) (*Snapshot, error) {
	src, err := c.openDirBackup(ctx, act, act.FileName)
	if err != nil {
		return nil, err
	}
	defer src.close()
	rc, err := src.open(ctx, dirManifest)
	if err != nil {
		return nil, fmt.Errorf("a pasta do backup não tem o catálogo (%s): %w", dirManifest, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(ctxRd(ctx, rc), 1<<30))
	if err != nil {
		return nil, err
	}
	if s := sha256.Sum256(b); act.Sha256 != "" && hex.EncodeToString(s[:]) != act.Sha256 {
		return nil, errors.New("o catálogo da pasta do backup não confere com o SHA-256 registrado na execução")
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("catálogo ilegível: %w", err)
	}
	cat, err := readSnapshot(zr)
	if err != nil {
		return nil, fmt.Errorf("catálogo ilegível: %w", err)
	}
	if len(cat.Archives) != 1 || cat.Archives[0] != act.FileName {
		return nil, errors.New("o catálogo da pasta é de outro backup")
	}
	return cat, nil
}

// sameContent lê o arquivo da origem e diz se ele tem o tamanho e o SHA-256 esperados (0.0.99).
func sameContent(ctx context.Context, cur string, size int64, sum string) (bool, error) {
	f, err := os.Open(cur)
	if err != nil {
		return false, err
	}
	defer f.Close()
	hs := sha256.New()
	n, err := io.Copy(hs, ctxRd(ctx, f))
	if err != nil {
		return false, err
	}
	return n == size && hex.EncodeToString(hs.Sum(nil)) == sum, nil
}

// baseHash é o SHA-256 de um item no retrato anterior ("" se não houver).
func baseHash(base *Snapshot, logical string) string {
	m, _ := base.Files.Get(logical)
	return m.H
}
