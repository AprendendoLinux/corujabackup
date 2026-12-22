//go:build !windows

package dbdump

import (
	"context"
	"errors"
	"io"
)

// Fora do Windows não há SQL Server local para o agente: o motor só explica isso.
type mssqlEngine struct{}

var errSQLWindows = errors.New("o SQL Server só é salvo por um agente Windows, na máquina onde a instância está instalada")

func newSQLServer() engine { return mssqlEngine{} }

func (mssqlEngine) ext() string                                            { return ".bak" }
func (mssqlEngine) defaultExclude() []string                               { return []string{"master", "model", "msdb", "tempdb"} }
func (mssqlEngine) list(context.Context, Runner, Config) ([]string, error) { return nil, errSQLWindows }
func (mssqlEngine) dump(context.Context, Runner, Config, string, io.Writer) (string, error) {
	return "", errSQLWindows
}
func (mssqlEngine) check(context.Context, Runner, Config, string, string) error { return errSQLWindows }
func (mssqlEngine) count(context.Context, Runner, Config, string) (int64, error) {
	return 0, errSQLWindows
}
func (mssqlEngine) version(context.Context, Runner, Config) string { return "" }

// SQLServerInstances: fora do Windows, nenhuma.
func SQLServerInstances() []string { return nil }
