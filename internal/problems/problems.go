// Package problems mantém a área de Problemas (0.0.61): lê as execuções terminadas e o contato dos agentes e abre,
// atualiza e resolve os problemas sozinho. Roda no Server, a cada 30 s.
package problems

import (
	"context"
	"log/slog"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/version"
)

const (
	// OfflineAfter: um agente sem contato há mais tempo que isso vira um problema (o mesmo padrão do aviso de agente offline)
	OfflineAfter = 15 * time.Minute
	// BackWithin: contato recente o bastante para o agente contar como de volta (a janela de "online" do painel)
	BackWithin = 90 * time.Second
	every      = 30 * time.Second
	batch      = 500
)

type Tracker struct {
	Store *store.Store
	Log   *slog.Logger
	Now   func() time.Time
}

// Tick analisa o que terminou desde a última vez e o estado dos agentes.
func (t *Tracker) Tick(ctx context.Context) error {
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	for {
		runs, err := t.Store.PendingProblemRuns(ctx, batch)
		if err != nil {
			return err
		}
		for _, r := range runs {
			if err := t.Store.TrackRun(ctx, r, version.Version); err != nil {
				return err
			}
		}
		if len(runs) < batch {
			break
		}
	}
	return t.Store.TrackAgents(ctx, now(), OfflineAfter, BackWithin, version.Version)
}

func (t *Tracker) Run(ctx context.Context) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := t.Tick(ctx); err != nil && ctx.Err() == nil && t.Log != nil {
			t.Log.Warn("problemas: falha ao analisar as execuções", "erro", err.Error())
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}
