package agentcore

// Conferência da cadeia antes de um incremental (0.0.36): o retrato local diz qual foi o último backup, mas não garante
// que os arquivos dele ainda existem. Se o full da cadeia (ou um incremental do meio) foi apagado à mão, perdido com o
// disco ou some do storage, um incremental novo não teria de onde ser restaurado. Antes de cada incremental o agente
// confere a cadeia onde o job guarda os backups; faltando alguma peça, o backup vira full (com aviso).
//
// Onde conferir: no destino do job (storage de rede ou nuvem), que é a cópia que precisa se sustentar sozinha; sem
// destino, na pasta do backup local. Se não der para conferir (storage fora do ar, Server desconectado, Server antigo),
// segue o incremental com um aviso no log: nesse caso o envio também falharia e o retrato não avançaria.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// chainCheck é o resultado da conferência: where diz onde foi feita; missing, o que falta (em ordem, o full primeiro).
type chainCheck struct {
	where   string
	missing []string
}

// brokenReason explica por que o backup vira full.
func (cc chainCheck) brokenReason() string {
	if len(cc.missing) == 0 {
		return ""
	}
	first := cc.missing[0]
	extra := ""
	if n := len(cc.missing) - 1; n > 0 {
		extra = fmt.Sprintf(" (e mais %d arquivo(s) da cadeia)", n)
	}
	return fmt.Sprintf("o arquivo %s da cadeia não foi encontrado em %s%s: um incremental não teria de onde ser restaurado", first, cc.where, extra)
}

// checkChainIfArchive confere a cadeia só nos backups em .tar.gz: no backup em pasta cada pasta é completa por si, e a
// falta da anterior já é tratada lá (RunDir começa completa).
func (c *Core) checkChainIfArchive(ctx context.Context, spec *pb.JobSpec, snap *Snapshot) (chainCheck, error) {
	if spec.Format == FormatDir || isDirBackup(snap.Last) {
		return chainCheck{}, nil
	}
	return c.checkChain(ctx, spec, snap)
}

// checkChain confere se os arquivos da cadeia de snap existem onde o job guarda os backups.
func (c *Core) checkChain(ctx context.Context, spec *pb.JobSpec, snap *Snapshot) (chainCheck, error) {
	names := snap.Archives
	if len(names) == 0 && snap.Last != "" {
		names = []string{snap.Last}
	}
	switch {
	case spec.Dest != nil && spec.CloudAccountId != 0:
		return c.checkChainDest(ctx, spec.Dest, names)
	case spec.CloudAccountId != 0:
		return c.checkChainCloud(ctx, spec.JobId, spec.CopyId, names)
	}
	return c.checkChainLocal(spec.DestSubdir, names)
}

func (c *Core) checkChainLocal(subdir string, names []string) (chainCheck, error) {
	cc := chainCheck{where: "pasta do backup local"}
	dir, err := c.localDir(subdir)
	if err != nil {
		return cc, err
	}
	cc.where = "pasta do backup local (" + c.shownPath(dir) + ")"
	for _, n := range names {
		st, err := os.Stat(filepath.Join(dir, n))
		switch {
		case errors.Is(err, os.ErrNotExist) || (err == nil && !st.Mode().IsRegular()):
			cc.missing = append(cc.missing, n)
		case err != nil:
			return cc, err
		}
	}
	return cc, nil
}

// checkChainDest lista a pasta do storage: uma listagem bem-sucedida sem o arquivo é ausência de verdade; uma
// listagem que falha é "não deu para conferir" (cada protocolo diz "não existe" de um jeito).
func (c *Core) checkChainDest(ctx context.Context, d *pb.DestSpec, names []string) (chainCheck, error) {
	cc := chainCheck{where: "storage"}
	cfg, err := destConfig(d)
	if err != nil {
		return cc, err
	}
	cc.where = "storage " + cfg.Type + " (" + cfg.Label() + ")"
	t, err := netdest.OpenTarget(ctx, cfg, c.destEnv(), d.Folder)
	if err != nil {
		return cc, err
	}
	defer t.Close()
	files, err := t.Conn().List(t.Folder())
	if err != nil {
		return cc, err
	}
	have := make(map[string]bool, len(files))
	for _, f := range files {
		have[f.Name] = true
	}
	for _, n := range names {
		if !have[n] {
			cc.missing = append(cc.missing, n)
		}
	}
	return cc, nil
}

// checkChainCloud pergunta ao Server (que tem as credenciais da nuvem) pelo primeiro byte de cada arquivo: NotFound é
// ausência; qualquer outro erro é "não deu para conferir".
func (c *Core) checkChainCloud(ctx context.Context, jobID, copyID int64, names []string) (chainCheck, error) {
	cc := chainCheck{where: "nuvem"}
	fn := c.fetcherFn()
	if fn == nil {
		return cc, errors.New("sem conexão com o Server")
	}
	for _, n := range names {
		err := func() error {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			st, err := fn(ctx, &pb.FetchRequest{JobId: jobID, FileName: n, Offset: 0, Length: 1, CopyId: copyID})
			if err == nil {
				_, err = st.Recv()
			}
			return err
		}()
		if err == nil {
			continue
		}
		if s, ok := status.FromError(err); ok && s.Code() == codes.NotFound {
			cc.missing = append(cc.missing, n)
			continue
		}
		return cc, fetchErr(err)
	}
	return cc, nil
}
