package main

// Arquivo de configuração do agente instalado por pacote (0.0.36): /etc/coruja-agent/coruja-agent.conf, no formato
// CHAVE=valor (linhas com # são comentários; aspas em volta do valor são opcionais).
//
//	TOKEN=cb1....   token de matrícula, gerado no painel (uso único; relido a cada conexão, sem reiniciar: um token novo matricula de novo)
//	PORTA=23847     porta em que o agente espera a conexão do Server (mudou: systemctl restart coruja-agent)
//
// As opções avançadas usam os mesmos nomes das variáveis de ambiente (CORUJA_BACKUP_DIR, CORUJA_ALLOWED_PATHS...).
// Uma variável já definida no ambiente vale mais que o arquivo.

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultConfig é o arquivo de configuração do pacote .deb/.rpm (no Windows, o do instalador: veja platform_windows.go).
var DefaultConfig = platformConfig

// configPath devolve o arquivo de configuração a usar ("" = nenhum): CORUJA_CONFIG ou, se existir, o padrão do pacote.
func configPath() string {
	if p := os.Getenv("CORUJA_CONFIG"); p != "" {
		return p
	}
	if _, err := os.Stat(DefaultConfig); err == nil {
		return DefaultConfig
	}
	return ""
}

// readConfig lê o arquivo CHAVE=valor.
func readConfig(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("%s, linha %d: use CHAVE=valor", path, n)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[strings.ToUpper(k)] = v
	}
	return out, sc.Err()
}

// applyConfig leva as opções do arquivo para o ambiente (sem sobrescrever o que já está definido). O token não vai para
// o ambiente: ele é lido do arquivo por configToken.
func applyConfig(path string, vals map[string]string, log *slog.Logger) error {
	set := func(k, v string) {
		if _, ok := os.LookupEnv(k); !ok {
			_ = os.Setenv(k, v)
		}
	}
	for k, v := range vals {
		switch {
		case k == "TOKEN":
		case k == "PORTA" || k == "PORT":
			if v == "" {
				continue
			}
			p, err := strconv.Atoi(v)
			if err != nil || p < 1 || p > 65535 {
				return fmt.Errorf("%s: PORTA inválida (%q): use um número de 1 a 65535", path, v)
			}
			set("CORUJA_LISTEN", ":"+strconv.Itoa(p))
		case strings.HasPrefix(k, "CORUJA_"):
			if k == "CORUJA_CONFIG" {
				continue
			}
			set(k, v)
		default:
			log.Warn("opção desconhecida no arquivo de configuração (ignorada)", "arquivo", path, "opção", k)
		}
	}
	return nil
}

// configToken relê o token do arquivo ("" se não houver ou se o arquivo não puder ser lido).
func configToken(path string) string {
	vals, err := readConfig(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(vals["TOKEN"])
}

// waitToken espera aparecer um token (read) e o devolve; "" se o agente for encerrado antes.
func waitToken(ctx context.Context, log *slog.Logger, where string, read func() string) string {
	logged := false
	for {
		if t := read(); t != "" {
			log.Info("token de matrícula lido", "arquivo", where)
			return t
		}
		if !logged {
			log.Info("aguardando o token de matrícula (gerado em Agentes › Novo agente, no painel)", "arquivo", where)
			logged = true
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(3 * time.Second):
		}
	}
}
