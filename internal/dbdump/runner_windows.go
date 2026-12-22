//go:build windows

package dbdump

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// No Windows não há sh: o que o wrap faz (achar o cliente entre as alternativas e trocar @@USER@@/@@PASS@@ pelos
// valores do ambiente, sem que a senha apareça na linha de comando) é feito aqui. Os clientes são procurados no PATH e
// nas pastas onde os instaladores oficiais os colocam (que não costumam entrar no PATH do serviço).
func localCommand(ctx context.Context, c Cmd) (*exec.Cmd, error) {
	args := c.Args
	if len(args) >= 5 && args[0] == "sh" && args[1] == "-c" && args[2] == wrapper {
		tool, err := findTool(args[4])
		if err != nil {
			return nil, err
		}
		env := map[string]string{}
		for _, kv := range c.Env {
			if k, v, ok := strings.Cut(kv, "="); ok {
				env[k] = v
			}
		}
		rest := make([]string, 0, len(args)-5)
		for _, a := range args[5:] {
			switch a {
			case "@@USER@@":
				a = env["CB_USER"]
			case "@@PASS@@":
				a = env["CB_PASS"]
			}
			rest = append(rest, a)
		}
		args = append([]string{tool}, rest...)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), c.Env...)
	return cmd, nil
}

// toolDirs: onde os instaladores do Windows colocam os clientes de cada banco (a versão mais nova vem primeiro).
var toolDirs = []string{
	`%ProgramFiles%\MySQL\MySQL Server *\bin`,
	`%ProgramFiles%\MariaDB *\bin`,
	`%ProgramFiles%\PostgreSQL\*\bin`,
	`%ProgramFiles%\MongoDB\Tools\*\bin`,
	`%ProgramFiles%\MongoDB\Server\*\bin`,
	`%ProgramFiles%\mongosh`,
	`%ProgramFiles(x86)%\MySQL\MySQL Server *\bin`,
	`%ProgramFiles(x86)%\PostgreSQL\*\bin`,
	`C:\xampp\mysql\bin`,
	`C:\wamp64\bin\mysql\*\bin`,
	`C:\wamp64\bin\mariadb\*\bin`,
	`C:\laragon\bin\mysql\*\bin`,
}

// findTool acha o primeiro cliente das alternativas ("mariadb-dump|mysqldump") no PATH ou nas pastas conhecidas.
func findTool(alts string) (string, error) {
	names := strings.Split(alts, "|")
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	for _, n := range names {
		for _, d := range toolDirs {
			if p := newestMatch(filepath.Join(os.ExpandEnv(strings.NewReplacer("%ProgramFiles%", "${ProgramFiles}", "%ProgramFiles(x86)%", "${ProgramFiles(x86)}").Replace(d)), n+".exe")); p != "" {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("cliente de banco não encontrado (%s): instale-o nesta máquina (MySQL/MariaDB: o MySQL Server ou o MariaDB já trazem; PostgreSQL: o instalador oficial já traz; MongoDB: MongoDB Database Tools e mongosh) ou coloque a pasta dele no PATH do sistema",
		strings.Join(names, " ou "))
}

// newestMatch devolve o arquivo do padrão na pasta de versão mais nova (PostgreSQL\16 antes de PostgreSQL\9.6).
func newestMatch(pattern string) string {
	m, _ := filepath.Glob(pattern)
	if len(m) == 0 {
		return ""
	}
	sort.Slice(m, func(i, j int) bool { return versionLess(m[j], m[i]) })
	return m[0]
}

// versionLess compara caminhos pelos números que eles têm (10 > 9), e pelo texto quando empatam.
func versionLess(a, b string) bool {
	na, nb := numbers(a), numbers(b)
	for i := 0; i < len(na) && i < len(nb); i++ {
		if na[i] != nb[i] {
			return na[i] < nb[i]
		}
	}
	if len(na) != len(nb) {
		return len(na) < len(nb)
	}
	return a < b
}

func numbers(s string) []int {
	var out []int
	n, in := 0, false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n, in = n*10+int(r-'0'), true
			continue
		}
		if in {
			out = append(out, n)
		}
		n, in = 0, false
	}
	if in {
		out = append(out, n)
	}
	return out
}
