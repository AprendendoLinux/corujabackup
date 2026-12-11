package agentcore

// MikroTik (0.0.65): os arquivos de dentro do backup (config.rsc, o .rsc com dados sensíveis, o .backup e o info.txt)
// para baixar um a um, e a restauração direto no equipamento: o do job ou outro roteador.

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/mikrotik"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// ArchiveMember é um arquivo de dentro de um backup.
type ArchiveMember struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

const maxRouterFile = 64 << 20 // um .backup ou .rsc de roteador é pequeno; o limite só evita surpresas

// archiveMembers lista os arquivos de dentro do backup (pelo nome, sem a pasta).
func (c *Core) archiveMembers(ctx context.Context, act *pb.AgentAction, al *actionLog) ([]ArchiveMember, error) {
	files, fetched, err := c.obtain(ctx, act, al, []string{act.FileName}, map[string]string{act.FileName: act.Sha256})
	defer removeAll(fetched)
	if err != nil {
		return nil, err
	}
	var out []ArchiveMember
	err = eachMember(ctx, files[0], func(rel string) bool { return true }, func(h *tar.Header, _ io.Reader, rel string) error {
		if h.Typeflag == tar.TypeReg && path.Base(rel) != manifestName {
			out = append(out, ArchiveMember{Name: path.Base(rel), Size: h.Size})
		}
		return nil
	})
	return out, err
}

func removeAll(files []string) {
	for _, f := range files {
		_ = os.Remove(f)
	}
}

// memberBytes lê um arquivo de dentro do backup (pelo nome, sem a pasta).
func (c *Core) memberBytes(ctx context.Context, act *pb.AgentAction, al *actionLog, name string) ([]byte, error) {
	files, fetched, err := c.obtain(ctx, act, al, []string{act.FileName}, map[string]string{act.FileName: act.Sha256})
	defer removeAll(fetched)
	if err != nil {
		return nil, err
	}
	var data []byte
	found := false
	err = eachMember(ctx, files[0], func(rel string) bool { return path.Base(rel) == name }, func(h *tar.Header, r io.Reader, _ string) error {
		if h.Typeflag != tar.TypeReg || found {
			return nil
		}
		if h.Size > maxRouterFile {
			return fmt.Errorf("%s é grande demais para um arquivo de roteador (%s)", name, HumanBytes(h.Size))
		}
		found = true
		if data, err = io.ReadAll(ctxRd(ctx, r)); err != nil {
			return err
		}
		return errEnough
	})
	if err == nil && !found {
		err = fmt.Errorf("%s não está neste backup", name)
	}
	return data, err
}

// membersDownload envia ao navegador os arquivos escolhidos de dentro do backup: um só vai como ele mesmo; vários, num .zip.
func (c *Core) membersDownload(ctx context.Context, act *pb.AgentAction, al *actionLog, w *chunkWriter) (string, error) {
	want := map[string]bool{}
	for _, n := range act.Paths {
		if n == "" || strings.ContainsAny(n, `/\`) {
			return "", errors.New("nome de arquivo inválido")
		}
		want[n] = true
	}
	files, fetched, err := c.obtain(ctx, act, al, []string{act.FileName}, map[string]string{act.FileName: act.Sha256})
	defer removeAll(fetched)
	if err != nil {
		return "", err
	}
	keep := func(rel string) bool { return want[path.Base(rel)] }
	m := MeterFrom(ctx) // andamento pela leitura do backup (0.0.69)
	w.m = nil
	if len(want) == 1 {
		fname := act.Paths[0]
		w.name = fname
		m.Phase(PhaseSending, fname, UnitBytes, fileSize(files[0]))
		found := false
		err := eachMemberVia(ctx, files[0], m.Reader, keep, func(h *tar.Header, r io.Reader, _ string) error {
			if h.Typeflag != tar.TypeReg || found {
				return nil
			}
			found = true
			if _, err := io.Copy(w, ctxRd(ctx, r)); err != nil {
				return err
			}
			return errEnough
		})
		if err == nil && !found {
			err = fmt.Errorf("%s não está neste backup", fname)
		}
		return fname, err
	}
	fname := strings.TrimSuffix(act.FileName, ".tar.gz") + "-arquivos.zip"
	w.name = fname
	m.Phase(PhaseSending, fname, UnitBytes, fileSize(files[0]))
	return fname, zipFlat(ctx, files[0], m.Reader, keep, len(want), w)
}

// rebootWait é o tempo máximo de espera pelo roteador depois de reiniciar.
const rebootWait = 10 * time.Minute

// restoreMikrotik aplica um arquivo do backup num roteador.
func (c *Core) restoreMikrotik(ctx context.Context, act *pb.AgentAction, al *actionLog) error {
	mr := act.GetMikrotik()
	if mr == nil || mr.File == "" || strings.ContainsAny(mr.File, `/\`) {
		return errors.New("pedido inválido: escolha o arquivo do backup")
	}
	spec, _ := c.specOf(act)
	var job mikrotik.Config
	if spec != nil {
		job = MikrotikConfigFrom(spec.Mikrotik)
	}
	conn := job // o acesso usado nesta restauração: o do job ou o informado (outro roteador, ou o admin para zerar)
	other := false
	if r := mr.Router; r != nil && r.Host != "" {
		conn = MikrotikConfigFrom(r)
		other = !strings.EqualFold(r.Host, job.Host) || (r.Port != 0 && int(r.Port) != job.Port && !(job.Port == 0 && r.Port == 22))
	} else if r != nil && (r.User != "" || r.Password != "" || r.PrivateKey != "") { // mesmo roteador, outro usuário
		conn.User, conn.Password, conn.PrivateKey = r.User, r.Password, r.PrivateKey
	}
	if conn.Host == "" {
		return errors.New("não há um roteador para restaurar: informe o endereço")
	}
	isBackup := strings.HasSuffix(strings.ToLower(mr.File), ".backup")
	switch mr.Mode {
	case mikrotik.ModeBackupLoad:
		if !isBackup {
			return errors.New("\"carregar o .backup\" vale só para o arquivo .backup")
		}
	case mikrotik.ModeResetApply, mikrotik.ModeImport:
		if !strings.HasSuffix(strings.ToLower(mr.File), ".rsc") {
			return errors.New("esse modo vale só para um export .rsc")
		}
	default:
		return fmt.Errorf("modo de restauração desconhecido: %q", mr.Mode)
	}
	m := MeterFrom(ctx)
	// andamento (0.0.69): cada passo da restauração conta na barra ("passo 2 de 5"); a espera pelo roteador, em segundos
	nsteps := map[string]int{mikrotik.ModeBackupLoad: 5, mikrotik.ModeImport: 4, mikrotik.ModeResetApply: 6}[mr.Mode]
	k := 0
	step := func(detail string) {
		k++
		m.Phase(PhaseRouter, detail, UnitSteps, int64(nsteps))
		m.Set(int64(k - 1))
	}
	step("lendo " + mr.File + " do backup")
	data, err := c.memberBytes(ctx, act, al, mr.File)
	if err != nil {
		return err
	}
	al.logf("info", "%s lido do backup (%s)", mr.File, HumanBytes(int64(len(data))))
	where := conn.Host
	if other {
		where += " (outro roteador)"
	}
	step("conectando a " + where)
	al.logf("info", "conectando ao roteador %s com o usuário %s", where, conn.User)
	r, err := mikrotik.Dial(ctx, conn)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			r.Close()
		}
	}()
	before, err := r.Info()
	if err != nil {
		return err
	}
	al.logf("info", "roteador: %s, %s, RouterOS %s", before.Identity, before.Board, before.Version)
	if conn.HostKey == "" {
		conn.HostKey = before.HostKey
	}

	stamp := time.Now().Format("20060102-150405")
	var cleanup []string
	defer func() {
		if !closed {
			for _, f := range cleanup {
				r.Remove(f)
			}
		}
	}()
	switch mr.Mode {
	case mikrotik.ModeBackupLoad:
		pw := mr.BackupPassword
		if pw == "" {
			pw = job.BackupPassword
		}
		step("enviando " + mr.File)
		name, err := r.Upload("coruja-restaurar-"+stamp+".backup", data)
		if err != nil {
			return err
		}
		cleanup = append(cleanup, name)
		al.logf("info", "enviado ao roteador como %s; carregando (o roteador reinicia em seguida)", name)
		step("carregando o .backup")
		if err := r.LoadBackup(name, pw); err != nil {
			return err
		}
		cleanup = nil // o roteador já está reiniciando: o arquivo fica (é pequeno; o próximo backup não o inclui)
	case mikrotik.ModeImport:
		step("enviando " + mr.File)
		name, err := r.Upload("coruja-restaurar-"+stamp+".rsc", data)
		if err != nil {
			return err
		}
		cleanup = append(cleanup, name)
		step("aplicando o script (/import)")
		al.logf("info", "aplicando %s com /import", mr.File)
		if err := r.Import(name); err != nil {
			return err
		}
		al.logf("info", "script aplicado sem erros")
		info, _ := r.Info()
		return c.mikrotikDone(al, info, before)
	case mikrotik.ModeResetApply:
		step("enviando os scripts")
		ex, err := r.Upload("coruja-export-"+stamp+".rsc", mikrotik.ExportScript(data))
		if err != nil {
			return err
		}
		cleanup = append(cleanup, ex)
		access := job
		if other || access.User == "" {
			access = conn // outro roteador: mantém o acesso usado agora
		}
		group := ""
		if !other {
			group = r.UserGroup(access.User)
		}
		pub := ""
		if access.PrivateKey != "" {
			key, err := mikrotik.PublicKey(access.PrivateKey)
			if err != nil {
				return err
			}
			if pub, err = r.Upload("coruja-chave-"+stamp+".pub", key); err != nil {
				return err
			}
			cleanup = append(cleanup, pub)
		}
		self := "coruja-restaurar-" + stamp + ".rsc"
		sc, err := r.Upload(self, mikrotik.AccessScript(access, group, pub, ex, path.Base(self), conn))
		if err != nil {
			return err
		}
		cleanup = append(cleanup, sc)
		al.logf("info", "zerando o roteador e aplicando %s no boot (o acesso do usuário %s é recriado antes de tudo)", mr.File, access.User)
		step("zerando a configuração")
		if err := r.ResetApply(sc); err != nil {
			return err
		}
		cleanup = nil
	}
	r.Close()
	closed = true

	al.logf("info", "aguardando o roteador reiniciar e voltar (pode levar alguns minutos)")
	k++
	m.Phase(PhaseRebooting, fmt.Sprintf("passo %d de %d · %s", k, nsteps, where), UnitSeconds, int64(rebootWait/time.Second))
	tries := []mikrotik.Config{conn}
	if !other && job.User != "" && job.User != conn.User {
		tries = append(tries, job)
	}
	back, err := mikrotik.WaitBack(ctx, rebootWait, func(e time.Duration) {
		m.Set(int64(e / time.Second))
	}, tries...)
	if err != nil {
		return err
	}
	if mr.Mode == mikrotik.ModeResetApply { // o script roda no boot, às vezes depois do SSH subir: espera o fim
		step("aplicando a configuração do backup")
		ac := tries[0]
		ac.HostKey = back.HostKey
		rr, err := mikrotik.Dial(ctx, ac)
		if err != nil && len(tries) > 1 {
			ac = tries[1]
			ac.HostKey = back.HostKey
			rr, err = mikrotik.Dial(ctx, ac)
		}
		if err != nil {
			return fmt.Errorf("o roteador voltou, mas não foi possível conferir a configuração: %w", err)
		}
		defer rr.Close()
		if err := rr.ScriptDone(ctx, "coruja-restaurar-"+stamp+".rsc", 6*time.Minute); err != nil {
			return err
		}
		fails := rr.ScriptFailures()
		for _, f := range fails {
			al.logf("warn", "comando do backup que o roteador não aceitou: %s", f)
		}
		if len(fails) > 0 {
			al.logf("warn", "%d comando(s) do backup não foram aplicados (veja acima; comum quando o modelo é outro ou algo já vem de fábrica)", len(fails))
		}
		if info, err := rr.Info(); err == nil {
			back = info
		}
	}
	return c.mikrotikDone(al, back, before)
}

// mikrotikDone registra o fim (identidade e chave SSH de agora) e informa a chave ao Server, que atualiza o job quando o
// roteador é o dele e a chave mudou.
func (c *Core) mikrotikDone(al *actionLog, now, before mikrotik.Info) error {
	al.logf("info", "roteador de volta: %s, %s, RouterOS %s", now.Identity, now.Board, now.Version)
	if before.HostKey != "" && now.HostKey != "" && now.HostKey != before.HostKey {
		al.logf("warn", "a chave SSH do roteador mudou com a restauração (%s → %s)", before.HostKey, now.HostKey)
	}
	al.flush("ok", "restaurado no roteador", func(m *pb.ActionLog) { m.HostKey = now.HostKey })
	return nil
}
