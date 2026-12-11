package agentsrv

import (
	"sync"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// IndexState é o andamento da montagem da lista de arquivos de um backup num agente (0.0.69): o agente já mede a
// leitura (fase "cataloging", em bytes) e a envia a cada 2 s; o Server guarda só em memória, para a tela do Restaurar.
type IndexState struct {
	State    string          `json:"state"` // starting | running | ok | failed | canceled
	Phase    string          `json:"phase"`
	Pct      int             `json:"progress_pct"`
	Progress *store.Progress `json:"progress,omitempty"`
	Message  string          `json:"message,omitempty"`
	Started  time.Time       `json:"started_at"`
	Updated  time.Time       `json:"updated_at"`
}

// sem notícia do agente por este tempo, uma leitura "em andamento" é dada como interrompida (agente reiniciado, sem rede)
const indexStale = 3 * time.Minute

// quanto tempo o resultado final fica guardado para a tela
const indexKeep = time.Hour

type indexKey struct {
	agent int64
	run   string
}

var (
	indexMu  sync.Mutex
	indexing = map[indexKey]*IndexState{}
)

// IndexStarted marca que o Server pediu ao agente a leitura do backup (a tela já mostra a barra, antes do 1º andamento).
// Se a leitura já está em andamento no agente, nada muda: o agente ignora o pedido repetido e segue de onde está.
func IndexStarted(agentID int64, runUID string) {
	indexMu.Lock()
	defer indexMu.Unlock()
	now := time.Now()
	k := indexKey{agentID, runUID}
	if st, ok := indexing[k]; ok && (st.State == "starting" || st.State == "running") && now.Sub(st.Updated) < indexStale {
		return
	}
	indexing[k] = &IndexState{State: "starting", Phase: "cataloging", Started: now, Updated: now}
	for key, st := range indexing { // limpeza
		if now.Sub(st.Updated) > indexKeep {
			delete(indexing, key)
		}
	}
}

// IndexStatus devolve o andamento da leitura do backup no agente (ok=false: nada pedido recentemente).
func IndexStatus(agentID int64, runUID string) (IndexState, bool) {
	indexMu.Lock()
	defer indexMu.Unlock()
	st, ok := indexing[indexKey{agentID, runUID}]
	if !ok {
		return IndexState{}, false
	}
	out := *st
	if (out.State == "starting" || out.State == "running") && time.Since(out.Updated) > indexStale {
		out.State, out.Message = "failed", "o servidor parou de informar o andamento (reiniciado ou sem rede); tente de novo"
	}
	return out, true
}

// applyIndex guarda o andamento enviado pelo agente durante a leitura do backup.
func applyIndex(agentID int64, al *pb.ActionLog) {
	indexMu.Lock()
	defer indexMu.Unlock()
	now := time.Now()
	k := indexKey{agentID, al.RunUid}
	st, ok := indexing[k]
	if !ok {
		st = &IndexState{Started: now}
		indexing[k] = st
	}
	st.Updated = now
	switch al.State {
	case "running", "":
		st.State = "running"
		if al.Phase != "" {
			st.Phase = al.Phase
		}
		st.Pct = int(al.ProgressPct)
		if al.Phase != "" || al.ProgressDone > 0 || al.ProgressTotal > 0 {
			st.Progress = &store.Progress{Done: al.ProgressDone, Total: al.ProgressTotal, Unit: clip(al.ProgressUnit, 10),
				Detail: clip(al.PhaseDetail, 300), Rate: al.ProgressRate, ETA: al.ProgressEtaS}
		}
	default: // ok, failed, canceled
		st.State, st.Message = al.State, clip(al.Message, 500)
	}
}
