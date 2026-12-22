//go:build !windows

package main

import (
	"context"
	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"io"
	"log/slog"
	"os"
)

// IsWindowsAgent diz se este é o agente para Windows.
const IsWindowsAgent = false

const (
	platformConfig    = "/etc/coruja-agent/coruja-agent.conf"
	platformDataDir   = "/var/lib/coruja-agent"
	platformBackupDir = "/backups"
)

func platformCommand([]string) (bool, int) { return false, 0 }

func logOutput() io.Writer { return os.Stdout }

func runAsService(func(context.Context, context.CancelFunc) int) (bool, int) { return false, 0 }

func secureDataDir(string, string, *slog.Logger) {}

func publishStatus(context.Context, *agentcore.Core, string) {}
