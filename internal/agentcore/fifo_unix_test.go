//go:build !windows

package agentcore

import (
	"net"
	"syscall"
	"testing"
)

func mkfifo(p string) error { return syscall.Mkfifo(p, 0o644) }

// mksocket deixa um socket Unix no caminho (o listener fica aberto até o fim do teste).
func mksocket(t *testing.T, p string) bool {
	t.Helper()
	l, err := net.Listen("unix", p)
	if err != nil {
		t.Skip("socket Unix indisponível:", err)
	}
	t.Cleanup(func() { l.Close() })
	return true
}
