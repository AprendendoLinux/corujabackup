package httpapi

// Página Restaurar (0.0.37): o que ainda existe de cada backup do job. O histórico não sabe quando a retenção (ou alguém)
// apaga um arquivo; aqui o Server pergunta ao agente (pasta do backup local e storage de rede) e lista a nuvem, e marca
// cada execução como ok, apagada (o próprio arquivo sumiu) ou com a cadeia incompleta (um incremental cujo full, ou
// outro incremental antes dele, não existe mais: a restauração não teria de onde partir).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/bkname"
)

// Estados de presença de um backup.
const (
	presenceOK      = "ok"
	presenceMissing = "missing" // o arquivo (ou a pasta) do backup não existe mais
	presenceBroken  = "broken"  // o arquivo existe, mas falta uma peça da cadeia antes dele
)

type runPresence struct {
	State   string   `json:"state"`
	Missing []string `json:"missing,omitempty"` // para "broken": as peças da cadeia que faltam (o full primeiro)
	NoFull  bool     `json:"no_full,omitempty"` // para "broken": o full da cadeia nem está mais no histórico
}

type presenceResult struct {
	Checked  bool                   `json:"checked"`  // false: não deu para conferir tudo (veja errors); nada é marcado
	Where    []string               `json:"where"`    // onde foi conferido
	Errors   []string               `json:"errors"`   // o que não deu para conferir
	Runs     map[string]runPresence `json:"runs"`     // por id da execução
	Problems int                    `json:"problems"` // quantas execuções não podem ser restauradas
}

func (s *Server) jobPresence(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	job, err := s.Store.GetJob(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "job não encontrado")
		return
	}
	out := presenceResult{Where: []string{}, Errors: []string{}, Runs: map[string]runPresence{}}
	present := map[string]bool{}
	ok = true

	// agente: pasta do backup local e storage de rede
	if s.Agents == nil {
		ok = false
		out.Errors = append(out.Errors, "canal dos agentes indisponível")
	} else {
		payload, _ := json.Marshal(map[string]int64{"job_id": job.ID})
		raw, err := s.Agents.Call(r.Context(), job.AgentID, "backup_files", payload, 70*time.Second)
		var bf agentcore.BackupFilesResult
		switch {
		case errors.Is(err, agentsrv.ErrOffline):
			ok = false
			out.Errors = append(out.Errors, "o agente está offline")
		case err != nil && strings.HasPrefix(err.Error(), "chamada desconhecida"):
			ok = false
			out.Errors = append(out.Errors, "o agente é de uma versão antiga: atualize-o para conferir os arquivos")
		case err != nil:
			ok = false
			out.Errors = append(out.Errors, err.Error())
		case json.Unmarshal(raw, &bf) != nil:
			ok = false
			out.Errors = append(out.Errors, "resposta inválida do agente")
		default:
			if bf.LocalError != "" {
				ok = false
				out.Errors = append(out.Errors, "pasta do backup local: "+bf.LocalError)
			} else {
				out.Where = append(out.Where, "pasta do backup local")
				for _, n := range bf.Local {
					present[n] = true
				}
			}
			for _, cf := range bf.Copies { // cópias em storages de rede e S3 (0.0.47)
				if cf.Error != "" {
					ok = false
					out.Errors = append(out.Errors, "cópia em "+cf.Label+": "+cf.Error)
					continue
				}
				out.Where = append(out.Where, "cópia em "+cf.Label)
				for _, n := range cf.Files {
					present[n] = true
				}
			}
			if bf.HasDest {
				if bf.DestError != "" {
					ok = false
					out.Errors = append(out.Errors, "storage: "+bf.DestError)
				} else {
					out.Where = append(out.Where, "storage")
					for _, n := range bf.Dest {
						present[n] = true
					}
				}
			}
		}
	}
	// nuvem: o Server lista (só ele tem as credenciais)
	if job.CloudAccountID != nil && s.Clouds != nil {
		if cfg, err := s.Clouds.DestConfig(r.Context(), *job.CloudAccountID); err == nil && cfg == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
			names, err := s.Clouds.Files(ctx, *job.CloudAccountID, job.CloudFolder)
			cancel()
			if err != nil {
				ok = false
				out.Errors = append(out.Errors, "nuvem: "+err.Error())
			} else {
				out.Where = append(out.Where, "nuvem")
				for _, n := range names {
					present[n] = true
				}
			}
		}
	}
	// cópias nas nuvens: o Server lista, como no principal (as de rede o agente já listou)
	if copies, err := s.Store.CopiesOf(r.Context(), job); err == nil && s.Clouds != nil && job.Format != "dir" && !job.CloudDirect {
		for _, c := range copies {
			if cfg, err := s.Clouds.DestConfig(r.Context(), c.CloudAccountID); err != nil || cfg != nil {
				continue
			}
			name := "nuvem"
			if acc, err := s.Store.GetCloud(r.Context(), c.CloudAccountID); err == nil {
				name = acc.Name
			}
			ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
			names, err := s.Clouds.Files(ctx, c.CloudAccountID, c.CloudFolder)
			cancel()
			if err != nil {
				ok = false
				out.Errors = append(out.Errors, "cópia em "+name+": "+err.Error())
				continue
			}
			out.Where = append(out.Where, "cópia em "+name)
			for _, n := range names {
				present[n] = true
			}
		}
	}
	if !ok { // com um lugar sem resposta, "não achei" não quer dizer "não existe": nada é marcado
		writeJSON(w, 200, out)
		return
	}
	out.Checked = true

	runs, err := s.Store.ListRuns(r.Context(), job.ID, "", 5000)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	var files []bkname.File
	for _, x := range runs {
		if (x.Status == "ok" || x.Status == "warning") && x.OutputName != "" {
			files = append(files, bkname.File{Name: x.OutputName})
		}
	}
	for _, x := range runs {
		if (x.Status != "ok" && x.Status != "warning") || x.OutputName == "" {
			continue
		}
		p := runPresence{State: presenceOK}
		if !present[x.OutputName] {
			p.State = presenceMissing
		} else if _, inc, _ := bkname.Parse(x.OutputName, runPrefix(job, x.OutputName)); inc {
			chain := bkname.ChainUpTo(files, runPrefix(job, x.OutputName), x.OutputName)
			if len(chain) > 0 {
				if _, first, _ := bkname.Parse(chain[0], runPrefix(job, x.OutputName)); first {
					p.State, p.NoFull = presenceBroken, true
				}
			}
			for _, n := range chain[:max(len(chain)-1, 0)] {
				if !present[n] {
					p.State = presenceBroken
					p.Missing = append(p.Missing, n)
				}
			}
		}
		if p.State != presenceOK {
			out.Problems++
		}
		out.Runs[strconv.FormatInt(x.ID, 10)] = p
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
}
