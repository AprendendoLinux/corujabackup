package report

import (
	"regexp"
	"strconv"
	"strings"
)

// LogLine é uma linha do log de uma execução, como o agente gravou.
type LogLine struct {
	Level string
	Text  string
}

// DBResult é o resultado de um banco num backup de banco de dados.
type DBResult struct {
	Name   string
	Bytes  int64
	Tables int
	Saved  bool   // o dump foi salvo e conferido
	Err    string // por que não foi salvo
	Warn   string // aviso do dump (salvo, mas com ressalva)
	// Restore: resultado do teste de restauração real — "ok", "retry" (restaurou na nova tentativa), "failed" ou "" (não testado)
	Restore     string
	RestoreNote string
}

// RouterFile é um arquivo trazido do roteador MikroTik.
type RouterFile struct {
	Name, Size, What string
	Sensitive        bool
}

// RunDetail é o que o relatório mostra de uma execução além dos números: os bancos, as pastas, o roteador e as
// garantias. Sai das linhas do log que o agente grava (vale também para execuções antigas).
type RunDetail struct {
	Engine, Origin, ServerVersion string
	DBs                           []DBResult
	RestoreMode                   string // full (teste de restauração real) | structural | ""
	RestoreFailed                 bool
	Paths                         []string // pastas e arquivos protegidos (backup de arquivos)
	Incremental                   string   // resumo do incremental ("1.204 arquivo(s) novo(s) ou alterado(s)...")
	Archive                       string   // nome do arquivo gerado
	Integrity                     string   // "SHA-256 conferido e 32 itens legíveis"
	StoragePath                   string
	StorageVerified               string // sha256, quickxor...
	Copies                        []string
	RouterName, RouterOS          string
	RouterBoard                   string
	RouterFiles                   []RouterFile
}

var (
	reEngine     = regexp.MustCompile(`^motor: (\S+) · origem: (.+)$`)
	reVersion    = regexp.MustCompile(`^versão do servidor: (.+?) · \d+ banco\(s\)`)
	reDBOk       = regexp.MustCompile(`^banco (.+?): ([\d.]+ [KMGT]?i?B), (\d+) tabela\(s\)/coleção\(ões\), conferido$`)
	reDBFail     = regexp.MustCompile(`^banco (.+?): NÃO FOI SALVO: (.+)$`)
	reDBWarn     = regexp.MustCompile(`^banco (.+?): (.+)$`)
	reRtOK       = regexp.MustCompile(`^teste de restauração: (.+?) restaurado com (\d+) tabela`)
	reRtRetry    = regexp.MustCompile(`^teste de restauração: (.+?) restaurado na nova tentativa`)
	reRtLater    = regexp.MustCompile(`^teste de restauração: (.+?) não restaurou agora \((.+)\); tento de novo`)
	reRtTime     = regexp.MustCompile(`^teste de restauração: o tempo do teste .+; não testados: (.+)$`)
	reRtFail     = regexp.MustCompile(`^teste de restauração: (.+?): (restaurado com .+|restaurado, mas .+)$`)
	rePath       = regexp.MustCompile(`^(?:compactando|copiando) (/.*)$`)
	reArchive    = regexp.MustCompile(`^arquivo gerado: (\S+) \(`)
	reIntegrity  = regexp.MustCompile(`^verificação ok: (.+)$`)
	reStorage    = regexp.MustCompile(`^storage: (.+?) \(verificado por (\S+)\)$`)
	reCopy       = regexp.MustCompile(`^cópia em (.+?): .+ \(verificado por`)
	reIncr       = regexp.MustCompile(`^incremental sobre .+?: (.+)$`)
	reRouter     = regexp.MustCompile(`^roteador (.+?): RouterOS (.+?), (.+)$`)
	reRouterFile = regexp.MustCompile(`^(export da configuração|export com dados sensíveis|backup binário): (\S+) \(([^,;)]+)`)
)

// ParseLog lê as linhas do log de uma execução (não de um job com etapas: cada etapa tem o seu).
func ParseLog(lines []LogLine) RunDetail {
	var d RunDetail
	idx := map[string]int{}
	db := func(name string) *DBResult {
		i, ok := idx[name]
		if !ok {
			d.DBs = append(d.DBs, DBResult{Name: name})
			i = len(d.DBs) - 1
			idx[name] = i
		}
		return &d.DBs[i]
	}
	for _, l := range lines {
		t := strings.TrimSpace(l.Text)
		if m := reEngine.FindStringSubmatch(t); m != nil {
			d.Engine, d.Origin = m[1], m[2]
			continue
		}
		if m := reVersion.FindStringSubmatch(t); m != nil {
			d.ServerVersion = m[1]
			continue
		}
		if m := reDBOk.FindStringSubmatch(t); m != nil {
			x := db(m[1])
			x.Saved, x.Bytes = true, parseSize(m[2])
			x.Tables, _ = strconv.Atoi(m[3])
			continue
		}
		if m := reDBFail.FindStringSubmatch(t); m != nil {
			x := db(m[1])
			x.Saved, x.Err = false, m[2]
			continue
		}
		if strings.HasPrefix(t, "teste de restauração real: restaurando") {
			d.RestoreMode = "full"
			continue
		}
		if strings.HasPrefix(t, "conferência estrutural concluída") {
			d.RestoreMode = "structural"
			continue
		}
		if strings.HasPrefix(t, "TESTE DE RESTAURAÇÃO FALHOU") {
			d.RestoreFailed = true
			continue
		}
		if m := reRtFail.FindStringSubmatch(t); m != nil && l.Level == "error" {
			x := db(m[1])
			x.Restore, x.RestoreNote = "failed", m[2]
			continue
		}
		if m := reRtRetry.FindStringSubmatch(t); m != nil {
			x := db(m[1])
			x.Restore, x.RestoreNote = "retry", "restaurado na segunda tentativa (depende de outro banco)"
			continue
		}
		if m := reRtOK.FindStringSubmatch(t); m != nil {
			db(m[1]).Restore = "ok"
			continue
		}
		if m := reRtLater.FindStringSubmatch(t); m != nil {
			x := db(m[1])
			x.Restore, x.RestoreNote = "failed", m[2] // vira "retry" se restaurar na nova tentativa
			continue
		}
		if m := reRtTime.FindStringSubmatch(t); m != nil { // o tempo do teste acabou antes destes bancos (0.0.96)
			for _, name := range strings.Split(m[1], ", ") {
				if name = strings.TrimSpace(name); name != "" {
					x := db(name)
					x.Restore, x.RestoreNote = "failed", "não testado: o tempo do teste de restauração acabou antes dele"
				}
			}
			continue
		}
		if strings.HasPrefix(t, "teste de restauração") {
			continue
		}
		if m := reDBWarn.FindStringSubmatch(t); m != nil && l.Level == "warn" {
			db(m[1]).Warn = m[2]
			continue
		}
		if m := rePath.FindStringSubmatch(t); m != nil {
			d.Paths = append(d.Paths, m[1])
			continue
		}
		if m := reArchive.FindStringSubmatch(t); m != nil {
			d.Archive = m[1]
			continue
		}
		if m := reIntegrity.FindStringSubmatch(t); m != nil {
			d.Integrity = m[1]
			continue
		}
		if m := reStorage.FindStringSubmatch(t); m != nil {
			d.StoragePath, d.StorageVerified = m[1], m[2]
			continue
		}
		if m := reCopy.FindStringSubmatch(t); m != nil {
			d.Copies = append(d.Copies, m[1])
			continue
		}
		if m := reIncr.FindStringSubmatch(t); m != nil {
			d.Incremental = m[1]
			continue
		}
		if m := reRouter.FindStringSubmatch(t); m != nil {
			d.RouterName, d.RouterOS, d.RouterBoard = m[1], m[2], m[3]
			continue
		}
		if m := reRouterFile.FindStringSubmatch(t); m != nil {
			f := RouterFile{Name: m[2], Size: strings.TrimSpace(m[3])}
			switch m[1] {
			case "export da configuração":
				f.What = "Configuração completa (texto, sem senhas)"
			case "export com dados sensíveis":
				f.What, f.Sensitive = "Configuração com senhas e chaves", true
			default:
				f.What = "Backup binário do RouterOS (cifrado)"
			}
			d.RouterFiles = append(d.RouterFiles, f)
		}
	}
	// os bancos que só apareceram no teste (sem a linha do dump) ficam como estão; os que não foram testados, sem estado
	return d
}

// parseSize lê um tamanho como o agente escreve ("3.4 MiB", "1016.6 KiB", "12 B").
func parseSize(s string) int64 {
	f := strings.Fields(s)
	if len(f) != 2 {
		return 0
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"B": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}[f[1]]
	return int64(v * mult)
}

// HasDBs diz se a execução tem resultado por banco.
func (d RunDetail) HasDBs() bool { return len(d.DBs) > 0 }

// DBCounts devolve quantos bancos foram salvos, quantos foram testados e quantos restauraram.
func (d RunDetail) DBCounts() (saved, total, tested, restored int) {
	for _, x := range d.DBs {
		total++
		if x.Saved {
			saved++
		}
		if x.Restore != "" {
			tested++
			if x.Restore == "ok" || x.Restore == "retry" {
				restored++
			}
		}
	}
	return
}

// EngineLabel é o nome do motor para o relatório.
func (d RunDetail) EngineLabel() string {
	name := map[string]string{"mysql": "MySQL", "mariadb": "MariaDB", "postgres": "PostgreSQL", "postgresql": "PostgreSQL", "mongodb": "MongoDB", "mongo": "MongoDB", "mssql": "SQL Server", "sqlserver": "SQL Server"}[strings.ToLower(d.Engine)]
	if name == "" {
		name = d.Engine
	}
	v := d.ServerVersion
	if i := strings.IndexAny(v, "-+ "); i > 0 {
		v = v[:i]
	}
	if v != "" && v != "desconhecida" {
		name = strings.TrimSpace(name + " " + v)
	}
	return name
}
