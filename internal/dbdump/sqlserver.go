package dbdump

import (
	"context"
	"regexp"
	"strings"
)

// SQL Server (0.0.92): só numa instância instalada na máquina de um agente Windows. O backup é o nativo do SQL Server
// (BACKUP DATABASE ... WITH COPY_ONLY, CHECKSUM, conferido com RESTORE VERIFYONLY): o arquivo .bak é gravado pelo
// próprio serviço do SQL Server, por isso a instância precisa estar nesta máquina.
const (
	EngineSQLServer = "sqlserver"
	ModeLocal       = "local" // instância nesta máquina (Config.Host é o nome da instância; vazio = a padrão)
)

var sqlInstanceRE = regexp.MustCompile(`^[A-Za-z0-9_$#-]{1,32}$`)

// SQLServerInstance normaliza o nome da instância: "", ".", "localhost", "(local)" e "MSSQLSERVER" são a instância
// padrão (""); ".\SQLEXPRESS", "localhost\SQLEXPRESS" e "SQLEXPRESS" são a instância nomeada SQLEXPRESS. ok=false
// para nomes inválidos.
func SQLServerInstance(h string) (string, bool) {
	h = strings.TrimSpace(h)
	if i := strings.LastIndex(h, `\`); i >= 0 {
		host := strings.ToLower(h[:i])
		if host != "." && host != "localhost" && host != "(local)" && host != "127.0.0.1" {
			return "", false // outra máquina: o .bak seria gravado lá
		}
		h = h[i+1:]
	}
	switch strings.ToLower(h) {
	case "", ".", "localhost", "(local)", "127.0.0.1", "mssqlserver":
		return "", true
	}
	if !sqlInstanceRE.MatchString(h) {
		return "", false
	}
	return strings.ToUpper(h), true
}

// intoRestorer é um motor que restaura sozinho (sem Runner): o SQL Server lê o .bak pelo próprio serviço.
type intoRestorer interface {
	restoreInto(ctx context.Context, c Config, f DumpFile, target string, exists, overwrite bool, h Hooks) (int64, error)
}

// fileDumper é um motor que grava o backup direto num arquivo (o SQL Server grava o .bak; não há fluxo para copiar).
type fileDumper interface {
	dumpFile(ctx context.Context, c Config, db, path string, on func(int64), h Hooks) (warn string, err error)
}

// permChecker confere, no Testar conexão, se o login tem as permissões que o job vai precisar.
type permChecker interface {
	checkPerms(ctx context.Context, c Config, dbs []string, restore bool) error
}

// dropper apaga um banco (o temporário do teste de restauração na própria instância).
type dropper interface {
	drop(ctx context.Context, r Runner, c Config, db string) error
}

// sqlRunner é o "onde" de um job de SQL Server: os comandos vão pelo driver, nunca por um processo.
type sqlRunner struct{ inst string }

func (s sqlRunner) Where() string {
	if s.inst == "" {
		return "SQL Server nesta máquina (instância padrão)"
	}
	return "SQL Server nesta máquina (instância " + s.inst + ")"
}

func (sqlRunner) Run(context.Context, Cmd) (int, string, error) {
	return -1, "", errSQLNoProcess
}

type sqlNoProcess struct{}

func (sqlNoProcess) Error() string { return "o SQL Server não usa clientes externos" }

var errSQLNoProcess error = sqlNoProcess{}

// sqlYear: o nome comercial de cada versão principal do SQL Server.
func sqlYear(major string) string {
	switch major {
	case "11":
		return "2012"
	case "12":
		return "2014"
	case "13":
		return "2016"
	case "14":
		return "2017"
	case "15":
		return "2019"
	case "16":
		return "2022"
	case "17":
		return "2025"
	}
	return ""
}
