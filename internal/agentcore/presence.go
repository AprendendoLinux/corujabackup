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
	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// BackupFilesResult diz o que existe em cada lugar (só nomes de backup: .tar.gz e pastas do backup em pasta).
type BackupFilesResult struct {
	Local      []string `json:"local"`
	LocalError string   `json:"local_error,omitempty"`
	HasDest    bool     `json:"has_dest"`
	Dest       []string `json:"dest"`
	DestError  string   `json:"dest_error,omitempty"`
	// Copies: o que há em cada cópia de rede ou S3 do job (0.0.47)
	Copies []CopyFiles `json:"copies,omitempty"`
}

// CopyFiles: os backups de uma cópia em outro storage.
type CopyFiles struct {
	CopyID int64    `json:"copy_id"`
	Label  string   `json:"label"`
	Files  []string `json:"files"`
	Error  string   `json:"error,omitempty"`
}

// destBackups lista os backups (arquivos .tar.gz e pastas) da pasta do job num storage de rede.
func (c *Core) destBackups(ctx context.Context, d *pb.DestSpec) ([]string, error) {
	cfg, err := destConfig(d)
	if err != nil {
		return nil, err
	}
	tctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	t, err := netdest.OpenTarget(tctx, cfg, c.destEnv(), d.Folder)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	files, err := t.Conn().List(t.Folder())
	if err != nil {
		return nil, err
	}
	dirs, err := t.Conn().Dirs(t.Folder())
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, f := range files {
		if bkname.Any.MatchString(f.Name) {
			out = append(out, f.Name)
		}
	}
	for _, dn := range dirs {
		if bkname.IsDir(dn) {
			out = append(out, dn)
		}
	}
	return out, nil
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
		if names, err := c.destBackups(ctx, spec.Dest); err != nil {
			out.DestError = err.Error()
		} else {
			out.Dest = names
		}
	}
	for _, cp := range spec.Copies { // cópias em storages de rede e S3 (as nuvens o Server lista)
		if cp.Dest == nil {
			continue
		}
		cf := CopyFiles{CopyID: cp.CopyId, Label: copyName(cp), Files: []string{}}
		if names, err := c.destBackups(ctx, cp.Dest); err != nil {
			cf.Error = err.Error()
		} else {
			cf.Files = names
		}
		out.Copies = append(out.Copies, cf)
	}
	return json.Marshal(out)
}
