package httpapi

// Vários storages por job (0.0.47): as cópias em outros storages são validadas com as mesmas regras do storage
// principal (conta conectada, acesso e local de rede, pasta, retenção), sobre um job "virtual" com o storage da cópia.

import (
	"context"
	"fmt"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// copiesAgent: as cópias em outros storages chegaram na 0.0.47 do agente.
var copiesAgent = [3]int{0, 0, 47}

type copyIn struct {
	ID             int64  `json:"id"`
	CloudAccountID int64  `json:"cloud_account_id"`
	CloudFolder    string `json:"cloud_folder"`
	CloudKeep      int    `json:"cloud_keep"`
	CloudKeepDays  int    `json:"cloud_keep_days"`
	DestAccessID   *int64 `json:"dest_access_id"`
	DestShare      string `json:"dest_share"`
	DestBase       string `json:"dest_base"`
}

// sameStorage diz se dois jobs gravam no mesmo lugar (mesmo storage, acesso, local e pasta).
func sameStorage(a, b store.Job) bool {
	if a.CloudAccountID == nil || b.CloudAccountID == nil || *a.CloudAccountID != *b.CloudAccountID {
		return false
	}
	return a.DestShare == b.DestShare && a.DestBase == b.DestBase && strings.EqualFold(a.CloudFolder, b.CloudFolder)
}

// buildCopies valida as cópias do job j (já com o storage principal resolvido). in nil = mantém as gravadas (e as
// confere de novo: o storage principal ou o formato podem ter mudado).
func (s *Server) buildCopies(ctx context.Context, j *store.Job, in *[]copyIn) ([]store.JobCopy, string) {
	var list []copyIn
	if in != nil {
		list = *in
	} else if j.ID != 0 {
		old, err := s.Store.JobCopies(ctx, j.ID)
		if err != nil {
			return nil, "erro interno"
		}
		for _, c := range old {
			list = append(list, copyIn{ID: c.ID, CloudAccountID: c.CloudAccountID, CloudFolder: c.CloudFolder, CloudKeep: c.CloudKeep,
				CloudKeepDays: c.CloudKeepDays, DestAccessID: c.DestAccessID, DestShare: c.DestShare, DestBase: c.DestBase})
		}
	}
	if len(list) == 0 {
		return []store.JobCopy{}, ""
	}
	if len(list) > store.MaxCopies {
		return nil, fmt.Sprintf("no máximo %d cópias em outros storages por job", store.MaxCopies)
	}
	if j.CloudAccountID == nil {
		return nil, "as cópias em outros storages pedem um storage principal: escolha-o primeiro"
	}
	if j.Format == "dir" {
		return nil, "as cópias em outros storages valem só no formato .tar.gz (o backup em pasta vai só para o storage principal)"
	}
	if j.CloudDirect {
		return nil, "as cópias em outros storages não valem com a gravação direta no storage (a cópia sai do arquivo gerado no agente)"
	}
	a, err := s.Store.AgentByID(ctx, j.AgentID)
	if err != nil {
		return nil, "agente inexistente"
	}
	if a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, copiesAgent) {
		return nil, "o agente " + a.Name + " (versão " + a.AgentVersion + ") não envia cópias para outros storages: atualize-o para a versão 0.0.47 ou mais nova"
	}
	out := make([]store.JobCopy, 0, len(list))
	seen := []store.Job{*j}
	for i, ci := range list {
		n := i + 1
		acc, err := s.Store.GetCloud(ctx, ci.CloudAccountID)
		if err != nil {
			return nil, fmt.Sprintf("cópia %d: storage inexistente", n)
		}
		if acc.Status != "connected" {
			return nil, fmt.Sprintf("cópia %d: o storage %s ainda não está conectado", n, acc.Name)
		}
		vj := j.WithCopy(store.JobCopy{CloudAccountID: acc.ID})
		share, base := strings.TrimSpace(ci.DestShare), strings.TrimSpace(ci.DestBase)
		accID := int64(0)
		if ci.DestAccessID != nil {
			accID = *ci.DestAccessID
		}
		netDest, msg := s.jobNetDest(ctx, &vj, jobIn{DestAccessID: &accID, DestShare: &share, DestBase: &base})
		if msg != "" {
			return nil, fmt.Sprintf("cópia %d (%s): %s", n, acc.Name, msg)
		}
		if netDest != nil {
			if msg := destAgentCheck(netDest, a); msg != "" {
				return nil, fmt.Sprintf("cópia %d: %s", n, msg)
			}
		}
		vj.CloudFolder = strings.TrimSpace(ci.CloudFolder)
		if vj.CloudFolder == "" {
			vj.CloudFolder = autoCloudFolder(a.Name, j.Name)
		}
		f, err := cloud.CleanFolder(vj.CloudFolder)
		if err != nil {
			return nil, fmt.Sprintf("cópia %d: %s", n, err.Error())
		}
		vj.CloudFolder = f
		vj.CloudKeep, vj.CloudKeepDays = ci.CloudKeep, ci.CloudKeepDays
		if vj.CloudKeep < 0 || vj.CloudKeep > 3650 || vj.CloudKeepDays < 0 || vj.CloudKeepDays > 3650 {
			return nil, fmt.Sprintf("cópia %d: retenção inválida (0 a 3650)", n)
		}
		if vj.CloudKeep == 0 && vj.CloudKeepDays == 0 {
			return nil, fmt.Sprintf("cópia %d: defina a retenção (quantidade de cópias e/ou número de dias)", n)
		}
		for k, o := range seen {
			if sameStorage(o, vj) {
				if k == 0 {
					return nil, fmt.Sprintf("cópia %d: é o mesmo lugar do storage principal (escolha outro storage ou outra pasta)", n)
				}
				return nil, fmt.Sprintf("as cópias %d e %d gravam no mesmo lugar", k, n)
			}
		}
		seen = append(seen, vj)
		out = append(out, store.JobCopy{ID: ci.ID, JobID: j.ID, Pos: i, CloudAccountID: acc.ID, CloudFolder: vj.CloudFolder,
			CloudKeep: vj.CloudKeep, CloudKeepDays: vj.CloudKeepDays, DestAccessID: vj.DestAccessID, DestShare: vj.DestShare, DestBase: vj.DestBase})
	}
	return out, ""
}
