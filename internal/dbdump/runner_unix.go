//go:build !windows

package dbdump

import (
	"context"
	"os/exec"
)

// localCommand monta o comando no agente Linux: o wrap passa pelo sh, que acha o cliente e troca os marcadores.
func localCommand(ctx context.Context, c Cmd) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, c.Args[0], c.Args[1:]...)
	cmd.Env = append([]string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}, c.Env...)
	return cmd, nil
}
