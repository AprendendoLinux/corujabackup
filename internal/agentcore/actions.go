package agentcore

import (
	"archive/tar"
	"context"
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
	"sync"
	"sync/atomic"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/klauspost/compress/gzip"
	"google.golang.org/protobuf/proto"
)

var (
	backupFileRE = bkname.Any
	targetRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

type actionLog struct {
	c    *Core
	act  *pb.AgentAction
	mu   sync.Mutex
	buf  []*pb.LogLine
	last time.Time
	m    *Meter // andamento da ação (0.0.65): fase, quanto já foi, velocidade, estimativa
	// quanto foi restaurado (ou baixado) até agora, informado junto com o andamento
	bytes, items atomic.Int64
}

func (a *actionLog) logf(level, f string, args ...any) {
	txt := fmt.Sprintf(f, args...)
	a.c.log.Info(txt, "ação", a.act.Kind, "execução", a.act.RunUid)
	a.mu.Lock()
	a.buf = append(a.buf, &pb.LogLine{UnixMs: time.Now().UnixMilli(), Level: level, Text: txt})
	a.mu.Unlock()
}

// flush envia as linhas acumuladas (e o estado) ao Server; best effort.
func (a *actionLog) flush(state, msg string, mod func(*pb.ActionLog)) {
	a.mu.Lock()
	lines := a.buf
	a.buf = nil
	a.mu.Unlock()
	m := &pb.ActionLog{RunUid: a.act.RunUid, Kind: a.act.Kind, State: state, Message: msg, Logs: lines, ActionUid: a.act.ActionUid,
		Bytes: a.bytes.Load(), Items: a.items.Load()}
	if state == "running" && a.m != nil {
		st := a.m.State()
		m.Phase, m.ProgressPct, m.ProgressDone, m.ProgressTotal, m.ProgressUnit = st.Phase, int32(st.Pct), st.Done, st.Total, st.Unit
		m.PhaseDetail, m.ProgressRate, m.ProgressEtaS = st.Detail, st.Rate, st.ETA
	}
	if mod != nil {
		mod(m)
	}
	a.c.trySend(&pb.AgentMessage{Body: &pb.AgentMessage_ActionLog{ActionLog: m}})
}

// HandleAction executa, em segundo plano, uma ação pedida pelo Server sobre um backup já feito.
func (c *Core) HandleAction(parent context.Context, act *pb.AgentAction) {
	key := act.Kind + ":" + act.RunUid + ":" + act.DownloadId // downloads do mesmo backup podem correr juntos
	c.mu.Lock()
	if c.actions[key] {
		c.mu.Unlock()
		return
	}
	c.actions[key] = true
	c.mu.Unlock()
	go func() {
		defer func() { c.mu.Lock(); delete(c.actions, key); c.mu.Unlock() }()
		al := &actionLog{c: c, act: act, m: NewMeter(nil)}
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		ctx = WithMeter(ctx, al.m)
		if act.ActionUid != "" { // pode ser cancelada pelo Server, como um backup (0.0.65)
			c.mu.Lock()
			c.running[act.ActionUid] = func(bool) { cancel() }
			c.mu.Unlock()
			defer func() { c.mu.Lock(); delete(c.running, act.ActionUid); c.mu.Unlock() }()
		}
		// envia o andamento a cada 2 s
		done := make(chan struct{})
		go func() {
			t := time.NewTicker(2 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					al.flush("running", "", nil)
				case <-done:
					return
				}
			}
		}()
		var err error
		switch act.Kind {
		case "reupload":
			err = c.reupload(ctx, act, al)
		case "extract":
			err = c.extract(ctx, act, al)
		case "fetch":
			err = c.fetch(ctx, act, al)
		case "restore_files":
			err = c.restoreFiles(ctx, act, al)
		case "index":
			err = c.index(ctx, act, al)
		case "download":
			err = c.download(ctx, act, al)
		case "restore_db":
			err = c.restoreDB(ctx, act, al)
		case "restore_mikrotik":
			err = c.restoreMikrotik(ctx, act, al)
		default:
			err = fmt.Errorf("ação desconhecida: %s", act.Kind)
		}
		close(done)
		if err != nil && ctx.Err() != nil && parent.Err() == nil { // cancelada pelo usuário
			al.logf("warn", "cancelado pelo usuário: o que já tinha sido restaurado fica como está")
			al.flush("canceled", "cancelado pelo usuário", nil)
		} else if err != nil {
			al.logf("error", "falhou: %v", err)
			al.flush("failed", err.Error(), nil)
		}
	}()
}

// backupPath resolve (com validação) o arquivo de backup local de uma execução.
func (c *Core) backupPath(act *pb.AgentAction) (dest, file string, err error) {
	if !backupFileRE.MatchString(act.FileName) {
		return "", "", errors.New("nome de arquivo de backup inválido")
	}
	dest, err = c.localDir(act.Subdir)
	if err != nil {
		return "", "", err
	}
	file = filepath.Join(dest, act.FileName)
	if st, e := os.Stat(file); e != nil || !st.Mode().IsRegular() {
		return "", "", errors.New("o arquivo de backup não existe mais neste agente (a retenção local pode tê-lo removido)")
	}
	return dest, file, nil
}

func (c *Core) reupload(ctx context.Context, act *pb.AgentAction, al *actionLog) error {
	c.mu.Lock()
	spec := c.jobs[act.JobId]
	c.mu.Unlock()
	if spec == nil || spec.CloudAccountId == 0 {
		return errors.New("o job não tem destino de nuvem configurado neste agente (aguarde a sincronização)")
	}
	where := "a nuvem"
	if spec.Dest != nil {
		where = "o storage"
	}
	if act.CopyId != 0 { // cópia em outro storage (0.0.47)
		var cp *pb.CopySpec
		for _, x := range spec.Copies {
			if x.CopyId == act.CopyId {
				cp = x
			}
		}
		if cp == nil {
			return errors.New("esta cópia não existe mais no job neste agente (aguarde a sincronização)")
		}
		spec, where = copySpec(spec, cp), "a cópia em "+copyName(cp)
	}
	dest, file, err := c.backupPath(act)
	if err != nil {
		return err
	}
	st, _ := os.Stat(file)
	res := Result{OutputName: act.FileName, OutputPath: file, DestDir: dest, BytesOutput: st.Size(), Prefix: specPrefix(spec)}
	al.logf("info", "reenviando %s (%s) para %s", act.FileName, HumanBytes(st.Size()), where)
	last := -10
	info, err := c.upload(ctx, spec, act.RunUid, res, Hooks{Logf: al.logf}, func(pct int) {
		if pct-last >= 10 {
			last = pct
			al.logf("info", "enviando… %d%%", pct)
		}
	})
	if err != nil {
		return fmt.Errorf("o reenvio falhou: %w", err)
	}
	al.logf("info", "%s: %s (verificado por %s)", where, info.Path, info.VerifiedBy)
	for _, l := range info.Retention {
		al.logf("info", "%s: %s", where, l)
	}
	if info.SpaceWarn != "" {
		al.logf("warn", "%s: %s", where, info.SpaceWarn)
	}
	// o Server diz se pode apagar: o job não guarda no agente e o principal e todas as cópias têm o arquivo conferido
	if spec.Keep <= 0 && act.RemoveLocal {
		if os.Remove(file) == nil {
			al.logf("info", "cópia local removida (o storage e as cópias têm o arquivo verificado)")
		}
	}
	al.flush("ok", "reenviado", func(m *pb.ActionLog) {
		m.CloudStatus, m.CloudPath, m.CloudHash, m.CloudVerifiedBy, m.CopyId = "ok", info.Path, info.Hash, info.VerifiedBy, act.CopyId
	})
	return nil
}

func (c *Core) extract(ctx context.Context, act *pb.AgentAction, al *actionLog) error {
	if !targetRE.MatchString(act.Target) || strings.Contains(act.Target, "..") {
		return errors.New("nome de pasta de destino inválido")
	}
	if isDirBackup(act.FileName) { // backup em pasta: copia tudo dela para restores/<pasta>, conferindo cada arquivo
		all := proto.Clone(act).(*pb.AgentAction)
		all.Paths, all.Original, all.DestDir = []string{"/"}, false, ""
		return c.restoreFiles(ctx, all, al)
	}
	dest := filepath.Join(c.cfg.BackupDir, "restores", act.Target)
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("a pasta %s já existe; escolha outro nome", dest)
	}
	files, fetched, err := c.chainFiles(ctx, act, al)
	defer func() { // o que foi trazido do storage só para esta restauração não fica ocupando o agente
		for _, f := range fetched {
			_ = os.Remove(f)
		}
	}()
	if err != nil {
		return err
	}
	var n int
	var size int64
	var total int64
	for _, file := range files {
		if st, err := os.Stat(file); err == nil {
			total += st.Size()
		}
	}
	MeterFrom(ctx).Phase(PhaseRestoring, "", UnitBytes, total) // conta o arquivo compactado lido
	for i, file := range files {
		MeterFrom(ctx).Detail(fmt.Sprintf("%s (%d de %d)", filepath.Base(file), i+1, len(files)))
		if len(files) > 1 {
			al.logf("info", "aplicando %d de %d: %s", i+1, len(files), filepath.Base(file))
		} else {
			al.logf("info", "extraindo %s para %s", act.FileName, dest)
		}
		k, sz, man, err := extractOne(ctx, file, dest, al.logf)
		if err != nil {
			_ = os.RemoveAll(dest)
			return err
		}
		n, size = n+k, size+sz
		al.items.Store(int64(n))
		al.bytes.Store(size)
		if man != nil && len(man.Deleted) > 0 {
			removed := applyDeletions(dest, man.Deleted)
			al.logf("info", "%d item(ns) apagado(s) na origem desde o backup anterior foram removidos da restauração", removed)
		}
	}
	if act.OpenPerms {
		if err := openForAll(dest); err != nil {
			al.logf("warn", "não foi possível liberar as permissões de %s: %v", ShowPath(dest), err)
		}
		c.openRestoresDir()
		al.logf("info", "permissões liberadas em %s: %s", dest, openForAllWhat)
	}
	al.logf("info", "extração concluída: %d itens, %s, em %s", n, HumanBytes(size), dest)
	al.flush("ok", "extraído", func(m *pb.ActionLog) { m.Path = dest })
	return nil
}

// chainFiles devolve os arquivos locais a extrair, em ordem. Para um incremental, é a cadeia inteira (full primeiro);
// o que não estiver no agente é trazido do storage de rede do job (conferido pelo SHA-256), quando houver um.
func (c *Core) chainFiles(ctx context.Context, act *pb.AgentAction, al *actionLog) (files, fetched []string, err error) {
	chain, shas := act.Chain, act.ChainSha256
	if len(chain) == 0 { // um backup só (full): o mesmo caminho, com uma cadeia de um arquivo
		if !backupFileRE.MatchString(act.FileName) {
			return nil, nil, errors.New("nome de arquivo de backup inválido")
		}
		chain, shas = []string{act.FileName}, []string{act.Sha256}
	}
	if chain[len(chain)-1] != act.FileName {
		return nil, nil, errors.New("cadeia de restauração inconsistente")
	}
	if len(chain) > 1 {
		al.logf("info", "backup incremental: a restauração aplica %d arquivo(s) em ordem (o full e os incrementais até este)", len(chain))
	}
	shaOf := map[string]string{}
	for i, n := range chain {
		if i < len(shas) {
			shaOf[n] = shas[i]
		}
	}
	return c.obtain(ctx, act, al, chain, shaOf)
}

// specOf devolve a definição do job da ação: a do job de origem, enviada junto quando a restauração roda em outro servidor
// (0.0.65; foreign=true), ou a do próprio agente.
func (c *Core) specOf(act *pb.AgentAction) (spec *pb.JobSpec, foreign bool) {
	if s := act.GetSourceJob(); s != nil && s.JobId == act.JobId {
		return s, true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.jobs[act.JobId], false
}

// obtain devolve o caminho local de cada backup pedido: o que estiver na pasta do job no agente ou, senão, trazido do
// storage de rede do job (conferido pelo SHA-256 informado). fetched lista os trazidos, para apagar depois do uso.
func (c *Core) obtain(ctx context.Context, act *pb.AgentAction, al *actionLog, names []string, shaOf map[string]string) (files, fetched []string, err error) {
	dir, err := c.localDir(act.Subdir)
	if err != nil {
		return nil, nil, err
	}
	spec, foreign := c.specOf(act)
	var out, missing []string
	for _, name := range names {
		if !backupFileRE.MatchString(name) {
			return nil, fetched, errors.New("nome de arquivo de backup inválido")
		}
		p := filepath.Join(dir, name)
		// de outro servidor (0.0.65): o backup vem sempre do storage, conferido; nada do disco deste agente é usado
		if st, err := os.Stat(p); !foreign && err == nil && st.Mode().IsRegular() {
			out = append(out, p)
			continue
		}
		if spec == nil || spec.CloudAccountId == 0 {
			missing = append(missing, name)
			continue
		}
		if foreign {
			_ = os.Remove(p) // sobra de uma tentativa anterior: é trazido de novo e conferido
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fetched, err
		}
		m := MeterFrom(ctx)
		m.Phase(PhaseFetching, name, UnitBytes, sizeOf(act, name))
		stop := watchFetch(ctx, m, p, 0)
		err := c.fetchStored(ctx, spec, name, p, shaOf[name], al)
		stop()
		if err != nil && len(spec.Copies) > 0 && ctx.Err() == nil { // o storage principal falhou: tenta as cópias
			al.logf("warn", "%v; tentando as cópias em outros storages", err)
			if cerr := c.openFromCopies(ctx, spec, func(cs *pb.JobSpec) error {
				return c.fetchStored(ctx, cs, name, p, shaOf[name], al)
			}); cerr == nil {
				err = nil
			}
		}
		if err != nil {
			return nil, fetched, err
		}
		fetched = append(fetched, p)
		out = append(out, p)
	}
	if len(missing) > 0 {
		if len(names) == 1 {
			return nil, fetched, errors.New("o arquivo de backup não existe mais neste agente (a retenção local pode tê-lo removido): baixe-o da nuvem e copie para a pasta do backup local")
		}
		return nil, fetched, fmt.Errorf("faltam no agente arquivos de backup: %s (copie-os para a pasta do backup local, ou restaure um backup full)", strings.Join(missing, ", "))
	}
	return out, fetched, nil
}

// applyDeletions remove da restauração o que o incremental registrou como apagado na origem (sem sair de dest).
func applyDeletions(dest string, deleted []string) int {
	root, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return 0
	}
	n := 0
	for _, d := range deleted {
		rel := strings.TrimPrefix(path.Clean("/"+d), "/")
		if rel == "" {
			continue
		}
		target := filepath.Join(root, filepath.FromSlash(rel))
		parent, err := filepath.EvalSymlinks(filepath.Dir(target))
		if err != nil || !within(root, parent) || !within(root, target) {
			continue
		}
		if os.RemoveAll(target) == nil {
			n++
		}
	}
	return n
}

// ExtractArchive extrai um .tar.gz com segurança: nenhum item sai de dest (nomes com ".." ou absolutos são neutralizados) e
// nenhum arquivo é gravado através de link simbólico que aponte para fora.
func ExtractArchive(ctx context.Context, archive, dest string, logf func(level, f string, a ...any)) (items int, bytes int64, err error) {
	items, bytes, _, err = extractOne(ctx, archive, dest, logf)
	return items, bytes, err
}

// extractOne extrai um arquivo e devolve o manifesto do incremental (que não é gravado na restauração), se houver.
func extractOne(ctx context.Context, archive, dest string, logf func(level, f string, a ...any)) (items int, bytes int64, man *Manifest, err error) {
	return extractSel(ctx, archive, dest, "", logf, nil)
}

// extractSel é extractOne só com os itens aceitos por keep (caminho relativo, sem "/" inicial); keep nil = tudo. Com
// strip (ex.: "home/ana"), só o que está dentro dele é gravado, sem esse começo do caminho.
func extractSel(ctx context.Context, archive, dest, strip string, logf func(level, f string, a ...any), keep func(rel string) bool) (items int, bytes int64, man *Manifest, err error) {
	f, err := os.Open(archive)
	if err != nil {
		return 0, 0, nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(MeterFrom(ctx).Reader(f))
	if err != nil {
		return 0, 0, nil, err
	}
	root, err := extractRoot(dest)
	if err != nil {
		return 0, 0, nil, err
	}
	tr := tar.NewReader(gz)
	for {
		if ctx.Err() != nil {
			return items, bytes, man, ctx.Err()
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return items, bytes, man, nil
		}
		if err != nil {
			return items, bytes, man, err
		}
		rel := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		if rel == "" {
			continue
		}
		if keep != nil && rel != manifestName && !keep(rel) {
			continue
		}
		if rel == manifestName && h.Typeflag == tar.TypeReg { // manifesto do incremental: lido, não gravado
			var m Manifest
			if json.NewDecoder(io.LimitReader(tr, 64<<20)).Decode(&m) == nil {
				man = &m
			}
			continue
		}
		if strip != "" { // grava a partir da pasta-mãe comum: home/ana/.ssh/x -> .ssh/x
			if !strings.HasPrefix(rel, strip+"/") {
				continue
			}
			rel = rel[len(strip)+1:]
		}
		ok, n, err := writeEntry(ctx, root, h, tr, rel, logf)
		if err != nil {
			return items, bytes, man, err
		}
		if ok {
			items++
			bytes += n
		}
	}
}

// extractRoot cria a pasta de destino e devolve o caminho real dela (os itens não podem sair dela).
func extractRoot(dest string) (string, error) {
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dest)
}

// writeEntry grava um item do tar em root/rel. Cada arquivo é gravado num temporário e renomeado no fim (nunca fica pela
// metade no lugar do original). ok = o item foi gravado (tipos não suportados e itens fora do destino são ignorados).
func writeEntry(ctx context.Context, root string, h *tar.Header, r io.Reader, rel string, logf func(level, f string, a ...any)) (ok bool, n int64, err error) {
	return writeEntryOpen(ctx, root, h, r, rel, logf, nil)
}

// writeEntryOpen é writeEntry; com op, o item gravado (e as pastas criadas para ele) fica com permissão 777.
func writeEntryOpen(ctx context.Context, root string, h *tar.Header, r io.Reader, rel string, logf func(level, f string, a ...any), op *opener) (ok bool, n int64, err error) {
	defer func() {
		if ok && err == nil {
			op.open(joinRel(root, rel))
		}
	}()
	target := filepath.Join(root, filepath.FromSlash(rel))
	if !within(root, target) {
		logf("warn", "item ignorado (fora da pasta de destino): %s", h.Name)
		return false, 0, nil
	}
	switch h.Typeflag {
	case tar.TypeDir:
		if err := os.MkdirAll(target, os.FileMode(h.Mode)&0o777|0o700); err != nil {
			return false, 0, err
		}
	case tar.TypeReg:
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return false, 0, err
		}
		if real, err := filepath.EvalSymlinks(filepath.Dir(target)); err != nil || !within(root, real) {
			logf("warn", "item ignorado (pasta aponta para fora do destino): %s", h.Name)
			return false, 0, nil
		}
		tmp := target + ".coruja-restaurando"
		_ = os.Remove(tmp)
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, os.FileMode(h.Mode)&0o777)
		if err != nil {
			return false, 0, err
		}
		n, err = io.Copy(out, ctxRd(ctx, r))
		cerr := out.Close()
		if err != nil || cerr != nil {
			_ = os.Remove(tmp)
			return false, 0, errors.Join(err, cerr)
		}
		_ = os.Chtimes(tmp, h.ModTime, h.ModTime)
		if os.Geteuid() == 0 {
			_ = os.Lchown(tmp, h.Uid, h.Gid) // como root, devolve o dono original
		}
		// rename troca o arquivo (ou link) que estiver no caminho, sem escrever através dele
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			return false, 0, err
		}
	case tar.TypeSymlink:
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return false, 0, err
		}
		_ = os.Remove(target)
		if err := os.Symlink(h.Linkname, target); err != nil {
			logf("warn", "link não criado (%s): %v", h.Name, err)
			return false, 0, nil
		}
	case tar.TypeFifo:
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return false, 0, err
		}
		if real, err := filepath.EvalSymlinks(filepath.Dir(target)); err != nil || !within(root, real) {
			logf("warn", "item ignorado (pasta aponta para fora do destino): %s", h.Name)
			return false, 0, nil
		}
		_ = os.Remove(target)
		if err := makeFifo(target, uint32(h.Mode)&0o777); err != nil {
			logf("warn", "pipe (fifo) não recriado (%s): %v", h.Name, err)
			return false, 0, nil
		}
		_ = os.Chmod(target, os.FileMode(h.Mode)&0o777) // o umask não pode cortar as permissões originais
		_ = os.Chtimes(target, h.ModTime, h.ModTime)
		if os.Geteuid() == 0 {
			_ = os.Lchown(target, h.Uid, h.Gid)
		}
	default:
		return false, 0, nil
	}
	return true, n, nil
}

func joinRel(root, rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }

// opener deixa com permissão 777 o que a restauração gravou, quando pedido na tela (para abrir os arquivos com qualquer
// usuário da máquina). Só mexe dentro de floors: os itens escolhidos (e o que há dentro deles) ou a pasta nova de
// restores/. Pastas que já existiam acima deles (no local original, /etc; numa pasta escolhida, ela mesma) ficam como estão.
// O modo é posto com chmod explícito: a umask do processo não deixaria o 0777 da criação valer.
type opener struct {
	floors []string
	done   map[string]bool
}

func newOpener(on bool, floors ...string) *opener {
	if !on {
		return nil
	}
	return &opener{floors: floors, done: map[string]bool{}}
}

func (o *opener) inside(p string) bool {
	for _, f := range o.floors {
		if within(f, p) {
			return true
		}
	}
	return false
}

func (o *opener) open(p string) {
	if o == nil {
		return
	}
	for first := true; o.inside(p); p, first = filepath.Dir(p), false {
		if !first && o.done[p] { // pastas acima já abertas (o item em si é sempre aberto: pode ter sido trocado agora)
			return
		}
		o.done[p] = true
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink == 0 {
			_ = os.Chmod(p, 0o777)
		}
		if parent := filepath.Dir(p); parent == p {
			return
		}
	}
}

// openTree deixa tudo dentro de root (inclusive) com permissão 777, sem seguir links simbólicos.
func openTree(root string) error {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink == 0 {
			_ = os.Chmod(p, 0o777)
		}
		return nil
	})
	return nil
}

// openRestoresDir deixa a pasta restores/ atravessável (0755) por outros usuários, para chegarem à restauração aberta.
func (c *Core) openRestoresDir() {
	_ = os.Chmod(filepath.Join(c.cfg.BackupDir, "restores"), 0o755)
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// fetchStored traz o arquivo name do storage do spec (nuvem, pelo Server; storage de rede, direto) para dst.
func (c *Core) fetchStored(ctx context.Context, spec *pb.JobSpec, name, dst, sha string, al *actionLog) error {
	where := "storage"
	if spec.CopyId != 0 {
		where = "cópia"
	}
	if spec.Dest == nil { // nuvem: só o Server lê, e entrega ao agente
		if err := c.fetchFromCloud(ctx, spec.JobId, spec.CopyId, name, dst, sha, al); err != nil {
			return fmt.Errorf("não foi possível trazer %s da nuvem (%s): %w", name, where, err)
		}
		return nil
	}
	cfg, err := destConfig(spec.Dest)
	if err != nil {
		return err
	}
	al.logf("info", "trazendo %s do %s %s (não está no agente)", name, where, cfg.Label())
	if _, err := netdest.Fetch(ctx, cfg, c.destEnv(), spec.Dest.Folder, name, dst, sha); err != nil {
		return fmt.Errorf("não foi possível trazer %s do %s: %w", name, where, err)
	}
	return nil
}
