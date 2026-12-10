package agentsrv

// Restauração em outro servidor (0.0.65): o agente que restaura recebe a definição do job de origem junto com a ação e,
// por um tempo, a autorização para ler os backups daquele job na nuvem (pelo Server) e para registrar o log da ação na
// execução de origem. Nada disso fica gravado: as autorizações vivem na memória do Server e expiram.

import (
	"context"
	"sync"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// GrantTTL é quanto dura a autorização de um agente sobre o job de outro (cobre a leitura de um backup grande).
const GrantTTL = 24 * time.Hour

type grantKey struct {
	agent, job int64
	run        string
}

var grants = struct {
	sync.Mutex
	m map[grantKey]grant
}{m: map[grantKey]grant{}}

type grant struct {
	owner int64 // agente dono do job (para o log da ação)
	exp   time.Time
}

// SourceSpec monta a definição do job j (de outro agente) para o agente target usar numa restauração, e o autoriza a
// ler os backups do job e a registrar o log da execução runUID.
func (s *Server) SourceSpec(_ context.Context, j store.Job, target int64, runUID string) *pb.JobSpec {
	sp := s.specFor(j)
	now := time.Now()
	grants.Lock()
	defer grants.Unlock()
	for k, g := range grants.m { // limpa as vencidas
		if now.After(g.exp) {
			delete(grants.m, k)
		}
	}
	exp := now.Add(GrantTTL)
	grants.m[grantKey{agent: target, job: j.ID}] = grant{owner: j.AgentID, exp: exp}
	if runUID != "" {
		grants.m[grantKey{agent: target, run: runUID}] = grant{owner: j.AgentID, exp: exp}
	}
	return sp
}

func granted(k grantKey) (grant, bool) {
	grants.Lock()
	defer grants.Unlock()
	g, ok := grants.m[k]
	if !ok || time.Now().After(g.exp) {
		return grant{}, false
	}
	return g, true
}

// jobGranted diz se o agente pode ler os backups do job de outro agente.
func jobGranted(agentID, jobID int64) bool {
	_, ok := granted(grantKey{agent: agentID, job: jobID})
	return ok
}

// runOwner devolve o dono da execução quando o log de uma ação vem de um agente autorizado a restaurá-la.
func runOwner(agentID int64, runUID string) (int64, bool) {
	g, ok := granted(grantKey{agent: agentID, run: runUID})
	return g.owner, ok
}
