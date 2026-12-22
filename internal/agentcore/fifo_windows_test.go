//go:build windows

package agentcore

import (
	"errors"
	"testing"
)

func mkfifo(string) error { return errors.New("o Windows não tem fifo") }

func mksocket(*testing.T, string) bool { return false }
