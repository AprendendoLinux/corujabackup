//go:build !windows

package agentcore

import (
	"context"
	"log/slog"
)

// sourceBase devolve a base de leitura das origens de um backup de arquivos. No Linux, a própria raiz da máquina.
func (c *Core) sourceBase(_ context.Context, _ []string, _ Hooks) (string, func()) {
	return c.cfg.HostRoot, func() {}
}

// CleanupShadows: no Linux, não há cópias de sombra.
func CleanupShadows(string, *slog.Logger) {}
