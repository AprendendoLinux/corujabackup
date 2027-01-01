package agentcore

import (
	"archive/tar"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/diskspace"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/slug"
)

// FilesJob é o que o executor precisa para salvar pastas num .tar.gz.
type FilesJob struct {
	Name string
	// Prefix é o prefixo dos arquivos (<agente>_<job>, enviado pelo Server); vazio = o formato antigo, pelo nome do job.
	Prefix   string
	Paths    []string
	Excludes []string
	Subdir   string
	Keep     int
	// SkipRetention: quem chama aplica a retenção depois (por exemplo, só após o envio à nuvem ser verificado).
	SkipRetention bool
	// OwnDirs são outras pastas onde o agente grava (além da pasta de backups) e que também ficam fora da origem.
	OwnDirs []string
	// DestPath, quando informado, é a pasta real onde gravar (escolhida na interface); senão, Subdir dentro da pasta de backups.
	DestPath string
	// Artifacts são as pastas de backup local escolhidas (deste e dos outros jobs): os arquivos gerados nelas ficam fora.
	Artifacts []ArtifactDir
	// DB != nil: job de banco de dados (o executor padrão usa RunDatabase em vez de RunFiles).
	DB *pb.DbSpec
	// Mikrotik != nil: job de roteador MikroTik.
	Mikrotik *pb.MikrotikSpec
	// out != nil: grava o .tar.gz direto num storage (modo direto), em vez de um arquivo na pasta de backups.
	out archiveOut
	// inc != nil: job incremental (com inc.base nil, este backup é o full que abre uma cadeia).
	inc *incPlan
}

type Result struct {
	// Stored é o resultado no storage quando o backup foi gravado direto nele (sem arquivo local).
	Stored *netdest.Result
	// Kind é "full" ou "incremental"; Snapshot é o novo retrato (jobs incrementais), gravado só se a execução terminar bem.
	Kind        string
	Snapshot    *Snapshot
	DBs         *DBContents // job de banco: o que o backup contém (para a restauração pela interface)
	OutputName  string
	OutputPath  string
	DestDir     string
	Prefix      string
	BytesSource int64
	BytesOutput int64
	Files       int64
	SHA256      string
	Warnings    int
	// Partial: o backup foi gerado e enviado, mas falta parte do que devia conter (ex.: bancos que não puderam ser
	// salvos). A execução termina como falha, com este texto como motivo, mesmo com o arquivo conferido (0.0.60).
	Partial string
}

type Hooks struct {
	Logf     func(level, format string, args ...any)
	Progress func(r Result)
	gone     *goneFiles // arquivos apagados durante o backup (trackGone)
}

func (h Hooks) log(level, f string, a ...any) {
	if h.Logf != nil {
		h.Logf(level, f, a...)
	}
}

var ErrCanceled = errors.New("backup cancelado")

// Slug transforma o nome do job em prefixo seguro de arquivo.
func Slug(s string) string { return slug.Of(s) }

// prefix é o prefixo dos arquivos do job.
func (j FilesJob) prefix() string {
	if j.Prefix != "" {
		return j.Prefix
	}
	return Slug(j.Name)
}

// specPrefix é o prefixo dos arquivos de um job: o enviado pelo Server (0.0.36+: <agente>_<job>) ou, de um Server antigo,
// o formato antigo (só o job).
func specPrefix(s *pb.JobSpec) string {
	if s.FilePrefix != "" {
		return s.FilePrefix
	}
	return Slug(s.Name)
}

// SafeSubdir resolve a subpasta do job dentro de backupDir e recusa qualquer coisa que escape dela.
func SafeSubdir(backupDir, subdir string) (string, error) {
	if subdir == "" || filepath.IsAbs(subdir) {
		return "", fmt.Errorf("pasta de destino inválida: %q", subdir)
	}
	clean := filepath.Clean(subdir)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("pasta de destino fora da área de backups: %q", subdir)
	}
	return filepath.Join(backupDir, clean), nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// RunFiles cria <backupDir>/<subdir>/<slug>-AAAAMMDD-HHMMSS.tar.gz, confere o arquivo (gzip + tar + SHA-256) e só
// então aplica a retenção. Em qualquer falha não deixa arquivo parcial.
func RunFiles(ctx context.Context, job FilesJob, hostRoot, backupDir string, loc *time.Location, now time.Time, h Hooks) (Result, error) {
	h = h.trackGone()
	defer h.logGone() // antes do "concluído": o resumo dos arquivos apagados durante o backup
	var res Result
	prefix := job.prefix()
	out := job.out
	dest := ""
	if out == nil {
		dest = job.DestPath
		if dest == "" {
			var err error
			if dest, err = SafeSubdir(backupDir, job.Subdir); err != nil {
				return res, err
			}
		}
		if err := os.MkdirAll(dest, 0o750); err != nil {
			return res, fmt.Errorf("não foi possível criar a pasta de destino: %w", err)
		}
		if u, err := diskspace.Of(dest); err == nil {
			h.log("info", "espaço livre no destino: %s", HumanBytes(u.Free))
		}
		out = &localOut{dest: dest}
	}
	inc := job.inc
	// o catálogo (estado de cada item e onde está o conteúdo) é montado em todo job de arquivos; num job
	// incremental ele também é a base do próximo backup
	cat := inc
	if cat == nil {
		cat = &incPlan{}
	}
	var baseFiles *fileIndex
	if inc != nil && inc.base != nil {
		baseFiles = inc.base.Files
	}
	cat.next = &Snapshot{Version: snapshotVersion, Files: newFileIndexLike(baseFiles)}
	kind := bkname.KindFull
	switch {
	case inc != nil && inc.base != nil:
		kind = bkname.KindInc
	case inc != nil && inc.manual:
		kind = bkname.KindManual // full pedido à mão: entra na semana do full agendado para a retenção
	}
	name, w, err := out.begin(prefix, loc, now, kind)
	if err != nil {
		return res, err
	}
	hash := newAsyncHash()
	defer hash.Sum() // encerra a goroutine do hash também nos caminhos de erro
	cw := &countingWriter{w: io.MultiWriter(w, hash)}
	bg := newBlockGz(cw, blockTarget)
	tw := tar.NewWriter(bg)
	// cada item começa num bloco novo quando o atual já passou do tamanho alvo (blocos sempre com itens inteiros)
	writeHeader := func(hdr *tar.Header) error {
		if bg.full() {
			if err := tw.Flush(); err != nil {
				return err
			}
			if err := bg.cut(); err != nil {
				return err
			}
		}
		return tw.WriteHeader(hdr)
	}
	var entries int64
	last := time.Now()

	fail := func(err error) (Result, error) { tw.Close(); bg.Close(); out.abort(); return res, err }

	// andamento: o total vem da medição das origens, que corre em paralelo (só metadados)
	m := MeterFrom(ctx)
	m.Phase(PhaseArchiving, "", UnitBytes, 0)
	mctx, stopMeasure := context.WithCancel(ctx)
	measured := make(chan struct{})
	go func() {
		measureSources(mctx, m, PhaseArchiving, UnitBytes, job, hostRoot, backupDir, dest, prefix)
		close(measured)
	}()
	endMeasure := func() { stopMeasure(); <-measured } // a medição nunca sobrevive à compactação (canal fechado: chamar de novo não trava)
	defer endMeasure()

	// a varredura das pastas e a leitura dos arquivos pequenos correm à frente, em paralelo; o tar é escrito aqui, na ordem
	walkErr := prefetchWalk(ctx, job, hostRoot, backupDir, dest, prefix, h, &res, inc, func(it *walkItem) error {
		cur, logical, info, link := it.cur, it.logical, it.info, it.link
		mode := info.Mode()
		meta := metaOf(info)
		meta.A = cat.current()
		record := func() { cat.next.Files.Set(logical, meta) }
		// incremental: o que não mudou desde o backup anterior fica de fora (mas continua no retrato, apontando
		// para o arquivo da cadeia que guarda o conteúdo)
		if inc != nil && !mode.IsDir() && inc.unchanged(logical, meta) {
			meta.A, meta.B = inc.archiveOf(logical)
			record()
			inc.same++
			if mode.IsRegular() {
				m.Add(info.Size()) // já está na cadeia: conta como feito
			}
			return nil
		}
		m.Note(logical)
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			res.Warnings++
			return nil
		}
		hdr.Name = strings.TrimPrefix(logical, "/")
		if mode.IsDir() {
			hdr.Name += "/"
		}
		if sys := sysOf(info); sys.Owner {
			hdr.Uid, hdr.Gid = sys.Uid, sys.Gid
		}
		hdr.Uname, hdr.Gname = "", ""
		if mode.IsRegular() {
			var n int64
			if pre := it.pre; pre != nil { // lido à frente
				if pre.openErr != nil {
					if h.readFailed(logical, pre.openErr) {
						res.Warnings++
					}
					m.Add(info.Size())
					return nil
				}
				if pre.err != nil {
					return pre.err
				}
				if err := writeHeader(hdr); err != nil {
					return err
				}
				meta.B = bg.current()
				if _, err := tw.Write(pre.data); err != nil {
					return err
				}
				n = int64(len(pre.data))
				m.Add(n)
			} else {
				src, err := os.Open(cur)
				if err != nil {
					if h.readFailed(logical, err) {
						res.Warnings++
					}
					m.Add(info.Size())
					return nil
				}
				defer src.Close()
				if err := writeHeader(hdr); err != nil {
					return err
				}
				meta.B = bg.current()
				if n, err = io.Copy(tw, io.LimitReader(ctxRd(ctx, m.Reader(src)), hdr.Size)); err != nil {
					return err
				}
			}
			if n < hdr.Size { // o arquivo encolheu durante a leitura: completa com zeros para manter o tar válido
				if _, err := io.CopyN(tw, zeroReader{}, hdr.Size-n); err != nil {
					return err
				}
				h.log("warn", "arquivo mudou durante o backup: %s", logical)
				res.Warnings++
			} else {
				record() // só entra no retrato o que foi lido por inteiro
			}
			if inc != nil {
				inc.reads++
			}
			res.BytesSource += hdr.Size
			res.Files++
		} else {
			if err := writeHeader(hdr); err != nil {
				return err
			}
			meta.B = bg.current()
			record()
			if mode.IsDir() {
				res.Files++
			}
		}
		entries++
		if h.Progress != nil && time.Since(last) > 2*time.Second {
			last = time.Now()
			r := res
			r.BytesOutput, r.OutputName = cw.n, name
			h.Progress(r)
		}
		return nil
	})
	endMeasure() // antes da conferência: a medição não pode mexer na fase seguinte
	if walkErr != nil {
		return fail(walkErr)
	}
	if entries == 0 {
		return fail(errors.New("nada foi salvo: nenhuma das origens existe ou todas foram excluídas"))
	}
	if inc != nil {
		m := Manifest{Format: 1, Kind: inc.kind(), Chain: name, Created: now.In(loc).Format(time.RFC3339), Deleted: deletedSince(inc.base, inc.next)}
		if inc.base != nil {
			m.Chain, m.Base = inc.base.Chain, inc.base.Last
		}
		b, _ := json.MarshalIndent(m, "", "  ")
		if err := writeHeader(&tar.Header{Name: manifestName, Mode: 0o640, Size: int64(len(b)), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
			return fail(err)
		}
		if _, err := tw.Write(b); err != nil {
			return fail(err)
		}
		entries++
		if inc.base != nil {
			h.log("info", "incremental sobre %s: %d arquivo(s) novo(s) ou alterado(s), %d sem mudança, %d apagado(s) desde o anterior", inc.base.Last, inc.reads, inc.same, len(m.Deleted))
		}
		res.Kind = inc.kind()
	}
	cat.next.Chain, cat.next.Last = name, name
	cat.next.Archives = []string{name}
	if inc != nil && inc.base != nil {
		cat.next.Chain = inc.base.Chain
		cat.next.Archives = append(append([]string{}, inc.base.Archives...), name)
	}
	res.Snapshot = cat.next
	if err := tw.Close(); err != nil {
		return fail(err)
	}
	if err := bg.Close(); err != nil {
		out.abort()
		return res, err
	}
	// índice de blocos: os dos arquivos anteriores da cadeia (do retrato base) e os deste
	cat.next.Blocks = map[string][]Block{}
	if inc != nil && inc.base != nil {
		for k, v := range inc.base.Blocks {
			cat.next.Blocks[k] = v
		}
	}
	cat.next.Blocks[name] = bg.blocks
	res.BytesOutput = cw.n
	res.SHA256 = hex.EncodeToString(hash.Sum())
	res.OutputName, res.Prefix = name, prefix
	h.log("info", "arquivo gerado: %s (%s, %d itens)", name, HumanBytes(res.BytesOutput), entries)
	if d, ok := out.(*directOut); ok {
		h.log("info", "conferindo o arquivo no storage")
		if err := out.commit(ctx, res.SHA256, entries); err != nil {
			return res, err
		}
		res.Stored = &d.result
		if d.result.VerifiedBy == "sha256" {
			h.log("info", "conferido no storage: SHA-256 relido e %d itens legíveis", entries)
		} else {
			h.log("info", "conferido no storage pelo tamanho (conferência rápida)")
		}
		return res, nil
	}
	if lo, ok := out.(*localOut); ok {
		lo.blocks = bg.blocks
	}
	if err := out.commit(ctx, res.SHA256, entries); err != nil {
		return res, err
	}
	res.OutputPath, res.DestDir = filepath.Join(dest, name), dest
	h.log("info", "verificação ok: SHA-256 conferido e %d itens legíveis", entries)

	if job.SkipRetention {
		return res, nil
	}
	if removed := ApplyRetention(dest, prefix, job.Keep); len(removed) > 0 {
		h.log("info", "retenção (manter %d): %d cópia(s) antiga(s) removida(s)", job.Keep, len(removed))
	}
	return res, nil
}

// walkSources percorre as origens do job aplicando as regras de sempre: exclusões, pastas do próprio agente, arquivos
// gerados pelos jobs nas pastas de backup local, sistemas de arquivos virtuais e tipos não suportados. visit recebe cada
// item salvável (link: o destino, nos links simbólicos); um erro de visit interrompe a varredura.
func walkSources(ctx context.Context, job FilesJob, hostRoot, backupDir, dest, prefix, verb string, h Hooks, res *Result,
	visit func(cur, logical string, info fs.FileInfo, link string) error) error {
	arts := job.Artifacts
	if dest != "" {
		arts = append([]ArtifactDir{{Path: dest, Prefix: prefix}}, arts...)
	}
	generated := newArtifacts(arts)
	skipInDir := map[string][]*regexp.Regexp{} // por pasta percorrida: o que o agente gerou nela
	virtual := readVirtualMounts()
	ex := NewExcluder(job.Excludes)
	own := findOwnDirs(append([]string{backupDir}, job.OwnDirs...)...)
	var sockets []string
	defer func() { logSockets(h, sockets) }()
	for _, p := range job.Paths {
		if ctx.Err() != nil {
			return ErrCanceled
		}
		real := rootJoin(hostRoot, p)
		live := rootJoin(liveBase(hostRoot), p) // fora da cópia de sombra (Windows): onde ficam as pastas do agente
		if _, err := os.Lstat(real); err != nil {
			// sem aviso, uma pasta movida deixaria de ser salva em silêncio (e os backups antigos dela sairiam pela retenção)
			if errors.Is(err, fs.ErrNotExist) {
				h.log("warn", "origem não encontrada (apagada, renomeada ou movida?): %s — ficou fora deste backup; se ela mudou de lugar, atualize as origens do job", ShowPath(p))
			} else {
				h.log("warn", "origem inacessível: %s (%v) — ficou fora deste backup", ShowPath(p), err)
			}
			res.Warnings++
			continue
		}
		// a origem escolhida está dentro de uma pasta do agente: avisa, em vez de simplesmente não salvar nada
		top := liveBase(hostRoot)
		if top == "" {
			top = "/"
		}
		if own.contains(live, ownTop(top)) {
			h.log("warn", "origem ignorada: %s fica dentro de uma pasta do próprio agente (o que é do agente não entra no backup)", ShowPath(p))
			res.Warnings++
			continue
		}
		h.log("info", "%s %s", verb, ShowPath(p))
		walkErr := filepath.WalkDir(real, func(cur string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ErrCanceled
			}
			logical := p
			if rel, rerr := filepath.Rel(real, cur); rerr == nil && rel != "." {
				logical = path.Join(p, filepath.ToSlash(rel))
			}
			if err != nil {
				if !h.vanished(logical, err) {
					h.log("warn", "sem acesso a %s: %v", logical, err)
					res.Warnings++
				}
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if ex.MatchEntry(logical, d.IsDir()) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				if h.readFailed(logical, err) {
					res.Warnings++
				}
				return nil
			}
			// as pastas do agente e as de backup local são reconhecidas pela identidade no disco; lendo de uma cópia de
			// sombra (Windows), a identidade é a da pasta de verdade
			idInfo := info
			if d.IsDir() && live != real {
				if li, err := os.Stat(rootJoin(liveBase(hostRoot), logical)); err == nil {
					idInfo = li
				}
			}
			if skip, why := systemEntry(logical, info); skip {
				if why != "" {
					h.log("info", "%s deixado de fora: %s", why, ShowPath(logical))
				}
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() && own.is(idInfo) {
				h.log("info", "pasta do próprio agente deixada de fora: %s", ShowPath(logical))
				return fs.SkipDir
			}
			for _, re := range skipInDir[filepath.Dir(cur)] {
				if cur != real && re.MatchString(d.Name()) {
					if d.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
			}
			// a pasta virtual entra vazia (para a restauração ter o ponto de montagem), sem o conteúdo
			var after error
			if d.IsDir() {
				if p := generated.patterns(idInfo); p != nil {
					skipInDir[cur] = p
				}
				if typ, ok := virtual[cur]; ok {
					h.log("info", "sistema de arquivos virtual deixado de fora: %s (%s)", logical, typ)
					after = fs.SkipDir
				}
			}
			mode := info.Mode()
			if mode&fs.ModeSocket != 0 {
				// socket: ponto de conversa de um programa em execução, sem conteúdo; o programa o recria ao iniciar
				sockets = append(sockets, logical)
				return nil
			}
			if !(mode.IsRegular() || mode.IsDir() || mode&fs.ModeSymlink != 0 || mode&fs.ModeNamedPipe != 0) {
				h.log("warn", "tipo de arquivo não suportado, ignorado: %s (%s)", logical, mode.Type())
				res.Warnings++
				return nil
			}
			link := ""
			if mode&fs.ModeSymlink != 0 {
				if link, err = os.Readlink(cur); err != nil {
					h.log("warn", "link ilegível %s: %v", logical, err)
					res.Warnings++
					return nil
				}
			}
			if err := visit(cur, logical, info, link); err != nil {
				return err
			}
			return after
		})
		if walkErr != nil {
			return walkErr
		}
	}
	return nil
}

// logSockets resume numa linha informativa os sockets deixados de fora (não são aviso: não guardam dados).
func logSockets(h Hooks, sockets []string) {
	if len(sockets) == 0 {
		return
	}
	shown := sockets
	if len(shown) > 5 {
		shown = shown[:5]
	}
	list := make([]string, len(shown))
	for i, s := range shown {
		list[i] = ShowPath(s)
	}
	more := ""
	if n := len(sockets) - len(shown); n > 0 {
		more = fmt.Sprintf(" e mais %d", n)
	}
	h.log("info", "%d socket(s) deixado(s) de fora (não guardam dados; o programa que os usa os recria ao iniciar): %s%s",
		len(sockets), strings.Join(list, ", "), more)
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// ApplyRetention mantém as keep cadeias mais novas do job (um full e os incrementais dele; num job só de fulls, as keep
// cópias mais novas) e apaga as outras. Só mexe em arquivos (e pastas de backups em pasta) com o padrão de nome do job.
func ApplyRetention(dir, prefix string, keep int) []string {
	ents, err := os.ReadDir(dir)
	if err != nil || keep < 1 {
		return nil
	}
	var files []bkname.File
	isDir := map[string]bool{}
	for _, e := range ents {
		switch {
		case e.Type().IsRegular():
			files = append(files, bkname.File{Name: e.Name()})
		case e.IsDir() && bkname.IsDir(e.Name()):
			files = append(files, bkname.File{Name: e.Name()})
			isDir[e.Name()] = true
		}
	}
	var removed []string
	for _, f := range bkname.Retention(files, prefix, keep, 0, time.Time{}) {
		rm := os.Remove
		if isDir[f.Name] {
			rm = os.RemoveAll
		}
		if rm(filepath.Join(dir, f.Name)) == nil {
			removed = append(removed, f.Name)
		}
	}
	return removed
}

func HumanBytes(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(u), 0
	for m := n / u; m >= u; m /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
