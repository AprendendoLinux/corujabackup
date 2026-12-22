//go:build windows

package agentcore

import "errors"

func mkfifo(string) error { return errors.New("o Windows não tem fifo") }
