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
	// Steps: num job com várias etapas, os nomes das etapas que vão para esta cópia (vazio = todas).
	Steps []string `json:"steps"`
}

// copyStepOK diz por que uma etapa não pode ir para uma cópia ("" = pode): a cópia sai do arquivo gerado no agente,
// depois do envio ao storage da etapa.
func copyStepOK(c *store.Job) string {
	switch {
	case c.CloudAccountID == nil:
		return "não tem storage (a cópia é feita depois do envio ao storage da etapa)"
	case c.Format == "dir":
		return "é em pasta (o backup em pasta vai só para o storage da etapa)"
	case c.CloudDirect:
		return "grava direto no storage (não há arquivo no agente para copiar)"
	}
	return ""
}

// sameStorage diz se dois jobs gravam no mesmo lugar (mesmo storage, acesso, local e pasta).
func sameStorage(a, b store.Job) bool {
	if a.CloudAccountID == nil || b.CloudAccountID == nil || *a.CloudAccountID != *b.CloudAccountID {
		return false
	}
	return a.DestShare == b.DestShare && a.DestBase == b.DestBase && strings.EqualFold(a.CloudFolder, b.CloudFolder)
}

// buildCopies valida as cópias do job j (já com o storage principal resolvido). in nil = mantém as gravadas (e as
// confere de novo: o storage principal ou o formato podem ter mudado). Num job com várias etapas, steps são as etapas
// (já resolvidas, com o storage de cada uma): cada cópia é conferida contra as etapas que ela copia, e a segunda volta
// diz os nomes dessas etapas (nil = todas) para o chamador gravar os ids depois de salvar as etapas.
func (s *Server) buildCopies(ctx context.Context, j *store.Job, in *[]copyIn, steps []*store.Job) ([]store.JobCopy, [][]string, string) {
	group := steps != nil
	var list []copyIn
	if in != nil {
		list = *in
	} else if j.ID != 0 {
		old, err := s.Store.JobCopies(ctx, j.ID)
		if err != nil {
			return nil, nil, "erro interno"
		}
		for _, c := range old {
			var names []string
			for _, st := range steps {
				if st.ID != 0 && len(c.Steps) > 0 && c.ForStep(st.ID) {
					names = append(names, st.StepLabel)
				}
			}
			if len(c.Steps) > 0 && len(names) == 0 {
				continue // as etapas desta cópia saíram do job
			}
			list = append(list, copyIn{ID: c.ID, CloudAccountID: c.CloudAccountID, CloudFolder: c.CloudFolder, CloudKeep: c.CloudKeep,
				CloudKeepDays: c.CloudKeepDays, DestAccessID: c.DestAccessID, DestShare: c.DestShare, DestBase: c.DestBase, Steps: names})
		}
	}
	if len(list) == 0 {
		return []store.JobCopy{}, nil, ""
	}
	if len(list) > store.MaxCopies {
		return nil, nil, fmt.Sprintf("no máximo %d cópias em outros storages por job", store.MaxCopies)
	}
	if !group {
		if j.CloudAccountID == nil {
			return nil, nil, "as cópias em outros storages pedem um storage principal: escolha-o primeiro"
		}
		if j.Format == "dir" {
			return nil, nil, "as cópias em outros storages valem só no formato .tar.gz (o backup em pasta vai só para o storage principal)"
		}
		if j.CloudDirect {
			return nil, nil, "as cópias em outros storages não valem com a gravação direta no storage (a cópia sai do arquivo gerado no agente)"
		}
	}
	a, err := s.Store.AgentByID(ctx, j.AgentID)
	if err != nil {
		return nil, nil, "agente inexistente"
	}
	if a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, copiesAgent) {
		return nil, nil, "o agente " + a.Name + " (versão " + a.AgentVersion + ") não envia cópias para outros storages: atualize-o para a versão 0.0.47 ou mais nova"
	}
	out := make([]store.JobCopy, 0, len(list))
	var labels [][]string
	seen := []store.Job{*j}
	if group {
		seen = nil // num job com etapas, cada cópia é comparada com o storage das etapas que ela copia
	}
	for i, ci := range list {
		n := i + 1
		acc, err := s.Store.GetCloud(ctx, ci.CloudAccountID)
		if err != nil {
			return nil, nil, fmt.Sprintf("cópia %d: storage inexistente", n)
		}
		if acc.Status != "connected" {
			return nil, nil, fmt.Sprintf("cópia %d: o storage %s ainda não está conectado", n, acc.Name)
		}
		vj := j.WithCopy(store.JobCopy{CloudAccountID: acc.ID})
		share, base := strings.TrimSpace(ci.DestShare), strings.TrimSpace(ci.DestBase)
		accID := int64(0)
		if ci.DestAccessID != nil {
			accID = *ci.DestAccessID
		}
		netDest, msg := s.jobNetDest(ctx, &vj, jobIn{DestAccessID: &accID, DestShare: &share, DestBase: &base})
		if msg != "" {
			return nil, nil, fmt.Sprintf("cópia %d (%s): %s", n, acc.Name, msg)
		}
		if netDest != nil {
			if msg := destAgentCheck(netDest, a); msg != "" {
				return nil, nil, fmt.Sprintf("cópia %d: %s", n, msg)
			}
		}
		vj.CloudFolder = strings.TrimSpace(ci.CloudFolder)
		if vj.CloudFolder == "" {
			vj.CloudFolder = autoCloudFolder(a.Name, j.Name)
		}
		f, err := cloud.CleanFolder(vj.CloudFolder)
		if err != nil {
			return nil, nil, fmt.Sprintf("cópia %d: %s", n, err.Error())
		}
		vj.CloudFolder = f
		vj.CloudKeep, vj.CloudKeepDays = ci.CloudKeep, ci.CloudKeepDays
		if vj.CloudKeep < 0 || vj.CloudKeep > 3650 || vj.CloudKeepDays < 0 || vj.CloudKeepDays > 3650 {
			return nil, nil, fmt.Sprintf("cópia %d: retenção inválida (0 a 3650)", n)
		}
		if vj.CloudKeep == 0 && vj.CloudKeepDays == 0 {
			return nil, nil, fmt.Sprintf("cópia %d: defina a retenção (quantidade de cópias e/ou número de dias)", n)
		}
		var names []string
		if group {
			byName := map[string]*store.Job{}
			for _, st := range steps {
				byName[strings.ToLower(st.StepLabel)] = st
			}
			var chosen []*store.Job
			for _, name := range ci.Steps {
				st := byName[strings.ToLower(strings.TrimSpace(name))]
				if st == nil {
					return nil, nil, fmt.Sprintf("cópia %d: a etapa \"%s\" não existe neste job", n, name)
				}
				if why := copyStepOK(st); why != "" {
					return nil, nil, fmt.Sprintf("cópia %d: a etapa \"%s\" %s", n, st.StepLabel, why)
				}
				chosen = append(chosen, st)
				names = append(names, st.StepLabel)
			}
			if len(chosen) == len(steps) {
				names = nil // todas as etapas: vale também para as que forem criadas depois
			}
			if len(chosen) == 0 { // todas: vale para as etapas que podem ter cópia
				for _, st := range steps {
					if copyStepOK(st) == "" {
						chosen = append(chosen, st)
					}
				}
				if len(chosen) == 0 {
					return nil, nil, fmt.Sprintf("cópia %d: nenhuma etapa pode ter cópia (elas precisam de um storage, no formato .tar.gz e sem a gravação direta)", n)
				}
			}
			for _, st := range chosen {
				if sameStorage(*st, vj) {
					return nil, nil, fmt.Sprintf("cópia %d: é o mesmo lugar do storage da etapa \"%s\" (escolha outro storage ou outra pasta)", n, st.StepLabel)
				}
			}
		}
		labels = append(labels, names)
		for k, o := range seen {
			if sameStorage(o, vj) {
				if k == 0 && !group {
					return nil, nil, fmt.Sprintf("cópia %d: é o mesmo lugar do storage principal (escolha outro storage ou outra pasta)", n)
				}
				if group {
					k++
				}
				return nil, nil, fmt.Sprintf("as cópias %d e %d gravam no mesmo lugar", k, n)
			}
		}
		seen = append(seen, vj)
		out = append(out, store.JobCopy{ID: ci.ID, JobID: j.ID, Pos: i, CloudAccountID: acc.ID, CloudFolder: vj.CloudFolder,
			CloudKeep: vj.CloudKeep, CloudKeepDays: vj.CloudKeepDays, DestAccessID: vj.DestAccessID, DestShare: vj.DestShare, DestBase: vj.DestBase})
	}
	return out, labels, ""
}
