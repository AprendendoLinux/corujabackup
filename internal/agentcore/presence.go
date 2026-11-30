package agentcore

// Quais backups de um job ainda existem (RPC "backup_files", 0.0.37): a página Restaurar marca os arquivos apagados e
// as cadeias incompletas (um incremental cujo full, ou outro incremental antes dele, não existe mais). O agente lista a
// pasta do backup local do job e o storage de rede; as nuvens o Server lista sozinho.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
)

// BackupFilesResult diz o que existe em cada lugar (só nomes de backup: .tar.gz e pastas do backup em pasta).
type BackupFilesResult struct {
	Local      []string `json:"local"`
	LocalError string   `json:"local_error,omitempty"`
	HasDest    bool     `json:"has_dest"`
	Dest       []string `json:"dest"`
	DestError  string   `json:"dest_error,omitempty"`
}

func (c *Core) backupFiles(ctx context.Context, payload []byte) ([]byte, error) {
	var req struct {
		JobID int64 `json:"job_id"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, errors.New("pedido inválido")
	}
	c.mu.Lock()
	spec := c.jobs[req.JobID]
	c.mu.Unlock()
	if spec == nil {
		return nil, errors.New("job desconhecido neste agente (aguarde a sincronização)")
	}
	out := BackupFilesResult{Local: []string{}, Dest: []string{}}
	if dir, err := c.localDir(spec.DestSubdir); err != nil {
		out.LocalError = err.Error()
	} else if ents, err := os.ReadDir(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		out.LocalError = err.Error()
	} else {
		for _, e := range ents {
			if bkname.Any.MatchString(e.Name()) && (e.IsDir() || e.Type().IsRegular()) {
				out.Local = append(out.Local, e.Name())
			}
		}
	}
	if spec.Dest != nil && spec.CloudAccountId != 0 {
		out.HasDest = true
		if err := func() error {
			cfg, err := destConfig(spec.Dest)
			if err != nil {
				return err
			}
			tctx, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()
			t, err := netdest.OpenTarget(tctx, cfg, c.destEnv(), spec.Dest.Folder)
			if err != nil {
				return err
			}
			defer t.Close()
			files, err := t.Conn().List(t.Folder())
			if err != nil {
				return err
			}
			dirs, err := t.Conn().Dirs(t.Folder())
			if err != nil {
				return err
			}
			for _, f := range files {
				if bkname.Any.MatchString(f.Name) {
					out.Dest = append(out.Dest, f.Name)
				}
			}
			for _, d := range dirs {
				if bkname.IsDir(d) {
					out.Dest = append(out.Dest, d)
				}
			}
			return nil
		}(); err != nil {
			out.DestError = err.Error()
		}
	}
	return json.Marshal(out)
}
