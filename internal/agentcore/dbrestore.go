package agentcore

// Restauração de bancos pela interface (0.0.24): o agente traz o backup (do agente ou do storage de rede), separa o
// dump de cada banco escolhido e o restaura no mesmo servidor do job — num banco novo (padrão) ou sobrescrevendo.

import (
	"archive/tar"
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/dbdump"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// DBContents é o que um backup de banco contém.
type DBContents struct {
	Engine  string            `json:"engine"`
	Version string            `json:"version"`
	Files   []dbdump.DumpFile `json:"files"`
}

func (s *State) dbContentsPath(jobID int64, archive string) (string, error) {
	p, err := s.catalogPath(jobID, archive)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(p, ".json.gz") + ".dbs.json", nil
}

// SaveDBContents guarda a lista de bancos de um backup.
func (s *State) SaveDBContents(jobID int64, archive string, d *DBContents) error {
	p, err := s.dbContentsPath(jobID, archive)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := writeAtomic(p, b); err != nil {
		return err
	}
	s.pruneCatalogs(jobID)
	return nil
}

func (s *State) loadDBContents(jobID int64, archive string) (*DBContents, error) {
	p, err := s.dbContentsPath(jobID, archive)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var d DBContents
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// dbContents devolve o que o backup contém: o guardado no agente ou, para backups antigos, o manifest.json do arquivo.
func (c *Core) dbContents(ctx context.Context, act *pb.AgentAction, al *actionLog) (*DBContents, error) {
	if c.st != nil {
		if d, err := c.st.loadDBContents(act.JobId, act.FileName); err == nil {
			return d, nil
		}
	}
	files, fetched, err := c.obtain(ctx, act, al, []string{act.FileName}, map[string]string{act.FileName: act.Sha256})
	defer func() {
		for _, f := range fetched {
			_ = os.Remove(f)
		}
	}()
	if err != nil {
		return nil, err
	}
	var d *DBContents
	err = eachMember(ctx, files[0], func(rel string) bool { return path.Base(rel) == "manifest.json" }, func(_ *tar.Header, r io.Reader, _ string) error {
		var m dbdump.Manifest
		if err := json.NewDecoder(io.LimitReader(r, 16<<20)).Decode(&m); err != nil {
			return err
		}
		d = &DBContents{Engine: m.Engine, Version: m.Version, Files: m.Databases}
		return errEnough
	})
	if err == nil && d == nil {
		err = errors.New("o arquivo não tem manifest.json (não parece um backup de banco do Coruja)")
	}
	if err != nil {
		return nil, err
	}
	if c.st != nil {
		_ = c.st.SaveDBContents(act.JobId, act.FileName, d)
	}
	return d, nil
}

// restoreDB restaura os bancos escolhidos (act.Paths = bancos do backup; act.Targets = nomes de destino; act.Original =
// sobrescrever se existir). O destino (0.0.65, act.DbTarget) pode ser o banco do job (ausente), outro servidor de banco
// (existing), um contêiner novo criado aqui (new_container) ou só os arquivos do dump numa pasta (dump_dir).
func (c *Core) restoreDB(ctx context.Context, act *pb.AgentAction, al *actionLog) error {
	t := act.GetDbTarget()
	mode := t.GetMode()
	if len(act.Paths) == 0 || (mode != "dump_dir" && len(act.Paths) != len(act.Targets)) {
		return errors.New("escolha os bancos a restaurar")
	}
	spec, foreign := c.specOf(act)
	if spec == nil || spec.Db == nil {
		return errors.New("job de banco desconhecido neste agente (aguarde a sincronização)")
	}
	if foreign && mode == "" {
		return errors.New("restauração em outro servidor sem destino: escolha o banco, um contêiner novo ou os arquivos do dump")
	}
	var cfg dbdump.Config
	switch mode {
	case "":
		cfg = DBConfigFrom(spec.Db)
	case "existing":
		cfg = DBConfigFrom(t.Db)
		cfg.Engine = spec.Db.Engine
	case "new_container", "dump_dir":
	default:
		return fmt.Errorf("destino de banco desconhecido: %q", mode)
	}
	if cfg.Mode == "docker" && !ContainerAllowed(c.cfg.AllowedContainers, cfg.Container) {
		return fmt.Errorf("este agente não tem permissão para acessar o contêiner %q (CORUJA_ALLOWED_CONTAINERS)", cfg.Container)
	}
	contents, err := c.dbContents(ctx, act, al)
	if err != nil {
		return err
	}
	engine := contents.Engine
	if engine == "" {
		engine = spec.Db.Engine
	}
	byDB := map[string]dbdump.DumpFile{}
	for _, f := range contents.Files {
		if f.DB != "" {
			byDB[f.DB] = f
		}
	}
	want := map[string]bool{}
	for i, src := range act.Paths {
		if _, ok := byDB[src]; !ok {
			return fmt.Errorf("o banco %q não está neste backup", src)
		}
		if mode != "dump_dir" && !dbdump.ValidName(act.Targets[i]) {
			return fmt.Errorf("nome de banco inválido: %q", act.Targets[i])
		}
		want[byDB[src].Name] = true
	}
	files, fetched, err := c.obtain(ctx, act, al, []string{act.FileName}, map[string]string{act.FileName: act.Sha256})
	defer func() {
		for _, f := range fetched {
			_ = os.Remove(f)
		}
	}()
	if err != nil {
		return err
	}
	if mode == "dump_dir" {
		return c.writeDumps(ctx, act, al, files[0], byDB)
	}
	work, err := os.MkdirTemp(c.cfg.BackupDir, ".tmp-restaurar-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work) // dumps com dados: não ficam no agente
	al.logf("info", "separando o dump de %d banco(s) do backup", len(act.Paths))
	// andamento: os bytes do .tar.gz lidos até achar os dumps pedidos (a leitura para assim que todos aparecem)
	meter := MeterFrom(ctx)
	meter.Phase(PhaseLocating, act.FileName, UnitBytes, fileSize(files[0]))
	got := map[string]string{}
	err = eachMemberVia(ctx, files[0], meter.Reader, func(rel string) bool { return want[path.Base(rel)] }, func(h *tar.Header, r io.Reader, rel string) error {
		if h.Typeflag != tar.TypeReg {
			return nil
		}
		p := filepath.Join(work, path.Base(rel))
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, ctxRd(ctx, r))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		got[path.Base(rel)] = p
		if err == nil && len(got) == len(want) {
			return errEnough
		}
		return err
	})
	if err != nil {
		return err
	}
	hooks := dbdump.Hooks{Logf: al.logf, Progress: dbProgress(MeterFrom(ctx))}
	var runner dbdump.Runner
	if mode == "new_container" {
		MeterFrom(ctx).Phase(PhaseCreatingDB, t.ContainerName, "", 0)
		cfg, err = dbdump.NewServer(ctx, c.docker, dbdump.NewServerOptions{Engine: engine, Version: contents.Version, Image: t.Image,
			Name: t.ContainerName, Port: int(t.Port), Password: t.Password}, hooks)
		if err != nil {
			return err
		}
		runner = dbdump.DockerRunner{C: c.docker, Container: cfg.Container}
		for _, src := range act.Paths { // views, triggers e rotinas: os donos existem no servidor novo, como na origem
			if n, err := dbdump.CreateDefinerAccounts(ctx, runner, cfg, got[byDB[src].Name]); err != nil {
				al.logf("warn", "%s: não foi possível criar as contas usadas como DEFINER: %v", src, err)
			} else if n > 0 {
				al.logf("info", "%s: %d conta(s) usada(s) como DEFINER (views, triggers, rotinas) criada(s) no servidor novo, com senha aleatória", src, n)
			}
		}
	} else if runner, err = dbdump.ResolveRunner(ctx, &cfg, c.docker); err != nil {
		return err
	}
	if mode != "" {
		ver := dbdump.ServerVersion(ctx, runner, cfg)
		al.logf("info", "servidor de destino: %s %s (%s); o backup é da versão %s", engine, ver, runner.Where(), contents.Version)
		if note := dbdump.CompatNote(engine, contents.Version, ver); note != "" {
			al.logf("warn", "%s", note)
		}
	}
	ok := 0
	for i, src := range act.Paths {
		f := byDB[src]
		f.Path = got[f.Name]
		if f.Path == "" {
			return fmt.Errorf("o dump de %s não foi encontrado no arquivo", src)
		}
		tgt := act.Targets[i]
		MeterFrom(ctx).SetStep(i+1, len(act.Paths))
		n, err := dbdump.RestoreInto(ctx, runner, cfg, f, tgt, act.Original, hooks)
		if err != nil {
			return fmt.Errorf("banco %s: %w", src, err)
		}
		switch {
		case n < 0:
			al.logf("info", "banco %s restaurado em %s", src, tgt)
		case n == f.Tables:
			al.logf("info", "banco %s restaurado em %s: %d tabela(s)/coleção(ões), igual ao backup", src, tgt, n)
		default:
			al.logf("warn", "banco %s restaurado em %s com %d tabela(s)/coleção(ões); o backup tinha %d", src, tgt, n, f.Tables)
		}
		ok++
		al.items.Store(int64(ok))
		al.bytes.Add(f.Bytes)
	}
	al.logf("info", "restauração de bancos concluída: %d banco(s)", ok)
	al.flush("ok", fmt.Sprintf("%d banco(s) restaurado(s)", ok), nil)
	return nil
}

// dumpDest é a pasta que recebe os arquivos do dump: a escolhida no servidor (act.DestDir) ou restores/<act.Target>.
func (c *Core) dumpDest(act *pb.AgentAction) (string, error) {
	if act.DestDir != "" {
		if !strings.HasPrefix(act.DestDir, "/") {
			return "", errors.New("pasta de destino inválida: escolha uma pasta do servidor")
		}
		return c.localDir(act.DestDir)
	}
	if !targetRE.MatchString(act.Target) || strings.Contains(act.Target, "..") {
		return "", errors.New("nome de pasta de destino inválido")
	}
	dest := filepath.Join(c.cfg.BackupDir, "restores", act.Target)
	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("a pasta %s já existe; escolha outro nome", dest)
	}
	return dest, nil
}

// writeDumps grava numa pasta os arquivos do dump dos bancos escolhidos, como estão no backup (0.0.65): para importar
// em qualquer servidor, quando aqui não há banco nem Docker.
func (c *Core) writeDumps(ctx context.Context, act *pb.AgentAction, al *actionLog, archive string, byDB map[string]dbdump.DumpFile) error {
	dest, err := c.dumpDest(act)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return err
	}
	want := map[string]string{} // arquivo do dump → banco
	for _, src := range act.Paths {
		want[byDB[src].Name] = src
	}
	n := 0
	// a barra acompanha a leitura do backup até o último dump pedido (0.0.69): contando só o que era gravado, ela
	// ficava parada enquanto o agente procurava os dumps dentro do backup
	m := MeterFrom(ctx)
	m.Phase(PhaseRestoring, fmt.Sprintf("procurando no backup o dump de %d banco(s)", len(want)), UnitBytes, fileSize(archive))
	err = eachMemberVia(ctx, archive, m.Reader, func(rel string) bool { return want[path.Base(rel)] != "" }, func(h *tar.Header, r io.Reader, rel string) error {
		if h.Typeflag != tar.TypeReg {
			return nil
		}
		p := filepath.Join(dest, path.Base(rel))
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
		if err != nil {
			return err
		}
		m.Detail(fmt.Sprintf("gravando o dump de %s (%d de %d)", want[path.Base(rel)], n+1, len(want)))
		k, err := io.Copy(f, ctxRd(ctx, r))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			al.logf("info", "dump do banco %s: %s (%s)", want[path.Base(rel)], p, HumanBytes(k))
			n++
			al.items.Store(int64(n))
			al.bytes.Add(k)
			if n == len(want) {
				return errEnough
			}
		}
		return err
	})
	if err != nil {
		return err
	}
	if n != len(want) {
		return fmt.Errorf("só %d de %d dump(s) foram encontrados no arquivo", n, len(want))
	}
	al.logf("info", "restauração de bancos concluída: %d dump(s) em %s", n, dest)
	al.flush("ok", fmt.Sprintf("%d dump(s) em %s", n, dest), nil)
	return nil
}

// dumpDownload escreve em w os dumps dos bancos de act.Paths (0.0.65): um só, como está; vários, num .zip.
func (c *Core) dumpDownload(ctx context.Context, act *pb.AgentAction, al *actionLog, w *chunkWriter) (string, error) {
	contents, err := c.dbContents(ctx, act, al)
	if err != nil {
		return "", err
	}
	byDB := map[string]dbdump.DumpFile{}
	for _, f := range contents.Files {
		if f.DB != "" {
			byDB[f.DB] = f
		}
	}
	want := map[string]bool{}
	for _, db := range act.Paths {
		f, ok := byDB[db]
		if !ok {
			return "", fmt.Errorf("o banco %q não está neste backup", db)
		}
		want[f.Name] = true
	}
	files, fetched, err := c.obtain(ctx, act, al, []string{act.FileName}, map[string]string{act.FileName: act.Sha256})
	defer func() {
		for _, f := range fetched {
			_ = os.Remove(f)
		}
	}()
	if err != nil {
		return "", err
	}
	fname := strings.TrimSuffix(act.FileName, ".tar.gz") + "-dumps.zip"
	// a barra acompanha a leitura do backup até o último dump pedido (0.0.69), e não só o que já foi enviado
	m := MeterFrom(ctx)
	w.m = nil
	if len(want) == 1 {
		fname = byDB[act.Paths[0]].Name
		w.name = fname
		m.Phase(PhaseSending, fname, UnitBytes, fileSize(files[0]))
		return fname, eachMemberVia(ctx, files[0], m.Reader, func(rel string) bool { return want[path.Base(rel)] }, func(h *tar.Header, r io.Reader, _ string) error {
			if h.Typeflag != tar.TypeReg {
				return nil
			}
			if _, err := io.Copy(w, ctxRd(ctx, r)); err != nil {
				return err
			}
			return errEnough
		})
	}
	w.name = fname
	m.Phase(PhaseSending, fname, UnitBytes, fileSize(files[0]))
	return fname, zipFlat(ctx, files[0], m.Reader, func(rel string) bool { return want[path.Base(rel)] }, len(want), w)
}

// zipFlat grava num .zip os arquivos de dentro do backup aceitos por keep, pelo nome sem a pasta.
// Com n > 0, a leitura para depois de n arquivos (todos os pedidos já foram gravados).
// wrap (ex.: o medidor de andamento) lê os bytes do .tar.gz.
func zipFlat(ctx context.Context, archive string, wrap func(io.Reader) io.Reader, keep func(rel string) bool, n int, w io.Writer) error {
	zw := zip.NewWriter(w)
	done := 0
	err := eachMemberVia(ctx, archive, wrap, keep, func(h *tar.Header, r io.Reader, rel string) error {
		if h.Typeflag != tar.TypeReg {
			return nil
		}
		zh := &zip.FileHeader{Name: path.Base(rel), Method: zip.Deflate, Modified: h.ModTime}
		if strings.HasSuffix(rel, ".gz") || strings.HasSuffix(rel, ".zst") || strings.HasSuffix(rel, ".backup") {
			zh.Method = zip.Store // já comprimido ou cifrado
		}
		zf, err := zw.CreateHeader(zh)
		if err != nil {
			return err
		}
		if _, err = io.Copy(zf, ctxRd(ctx, r)); err != nil {
			return err
		}
		if done++; n > 0 && done == n {
			return errEnough
		}
		return nil
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	return err
}
