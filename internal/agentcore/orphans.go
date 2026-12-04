package agentcore

// Faxina dos jobs excluídos (0.0.51): os catálogos e o retrato de um job ficam no disco do agente. Quando o job some
// da lista enviada pelo Server (excluído ou passado para outro agente), o agente anota o dia em que percebeu e, passados
// 7 dias sem ele voltar, apaga esses arquivos. A espera protege contra engano: um agente ligado por um tempo a outro
// Server, ou um Server com o banco restaurado de um backup antigo, não faz ninguém perder catálogos. Só a lista do
// Server conta como ausência; a lista gravada no disco do agente nunca.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const orphanGrace = 7 * 24 * time.Hour

func (s *State) orphansPath() string { return filepath.Join(s.dir, "orphans.json") }

// localJobs são os jobs com catálogo ou retrato no disco.
func (s *State) localJobs() map[int64]bool {
	out := map[int64]bool{}
	if ents, err := os.ReadDir(filepath.Join(s.dir, "catalogs")); err == nil {
		for _, e := range ents {
			if id, err := strconv.ParseInt(e.Name(), 10, 64); err == nil && e.IsDir() && id > 0 {
				out[id] = true
			}
		}
	}
	if ents, err := os.ReadDir(filepath.Join(s.dir, "snapshots")); err == nil {
		for _, e := range ents {
			if n, ok := strings.CutSuffix(e.Name(), ".json.gz"); ok {
				if id, err := strconv.ParseInt(n, 10, 64); err == nil && id > 0 {
					out[id] = true
				}
			}
		}
	}
	return out
}

// orphans: job -> quando (Unix) o agente percebeu que ele não está mais na lista do Server.
func (s *State) loadOrphans() map[int64]int64 {
	m := map[int64]int64{}
	if b, err := os.ReadFile(s.orphansPath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (s *State) saveOrphans(m map[int64]int64) error {
	if len(m) == 0 {
		if err := os.Remove(s.orphansPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, _ := json.Marshal(m)
	return writeAtomic(s.orphansPath(), b)
}

// MarkOrphans recebe os jobs que o Server mandou e anota os que têm arquivos no disco mas não vieram (e desfaz a
// anotação dos que voltaram ou já não têm nada no disco).
func (s *State) MarkOrphans(known map[int64]bool, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	local := s.localJobs()
	m := s.loadOrphans()
	for id := range local {
		if _, seen := m[id]; !known[id] && !seen {
			m[id] = now.Unix()
		}
	}
	for id := range m {
		if known[id] || !local[id] {
			delete(m, id)
		}
	}
	return s.saveOrphans(m)
}

// SweepOrphans apaga os catálogos e o retrato dos jobs ausentes há pelo menos 7 dias (menos os de busy) e devolve quais.
func (s *State) SweepOrphans(now time.Time, busy func(int64) bool) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.loadOrphans()
	var gone []int64
	for id, since := range m {
		if now.Sub(time.Unix(since, 0)) < orphanGrace || busy(id) {
			continue
		}
		dir := s.catalogDir(id)
		if err := os.RemoveAll(dir); err != nil {
			return gone, err
		}
		if err := os.Remove(s.snapshotPath(id)); err != nil && !os.IsNotExist(err) {
			return gone, err
		}
		catCache.forgetDir(dir)
		delete(m, id)
		gone = append(gone, id)
	}
	if len(gone) == 0 {
		return nil, nil
	}
	return gone, s.saveOrphans(m)
}
