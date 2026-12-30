// Package diagnose transforma o erro de uma execução numa orientação para quem lê (0.0.60): o que provavelmente
// aconteceu e o que fazer. Fica no Server (e não no agente) para que as dicas melhorem sem atualizar os agentes.
package diagnose

import (
	"fmt"
	"regexp"
	"strings"
)

type rule struct {
	re   *regexp.Regexp
	hint func(m []string) string
}

var rules = []rule{
	// MySQL: view que aponta para um banco que não existe mais (o caso do _XXX_sisgau_copia_limpo)
	{regexp.MustCompile("(?i)show create table `([^`]+)`'?: Unknown database '([^']+)'"), func(m []string) string {
		return fmt.Sprintf("A view %s aponta para o banco %s, que não existe mais no servidor. Na origem, corrija a view (ou apague-a, se não for usada) ou recrie o banco %s. Enquanto isso, o banco é salvo sem essa view.", q(m[1]), q(m[2]), q(m[2]))
	}},
	{regexp.MustCompile("(?i)View '([^']+)' references invalid table|\\(1356\\)"), func(m []string) string {
		v := "uma view"
		if len(m) > 1 && m[1] != "" {
			v = "a view " + q(m[1])
		}
		return "Na origem, " + v + " usa uma tabela, coluna ou função que não existe mais (ou sem permissão para o dono da view). Corrija ou apague a view; o resto do banco é salvo sem ela."
	}},
	{regexp.MustCompile("(?i)The user specified as a definer \\('([^']+)'@'([^']+)'\\) does not exist|\\(1449\\)"), func(m []string) string {
		return "Um objeto do banco (view, trigger ou rotina) tem como dono (DEFINER) uma conta que não existe mais no servidor de origem. Recrie a conta ou troque o DEFINER do objeto."
	}},
	// teste de restauração: dependência entre bancos
	{regexp.MustCompile("(?i)Table '([^'.]+)\\.([^']+)' doesn't exist"), func(m []string) string {
		return fmt.Sprintf("Um objeto (normalmente uma view) depende da tabela %s do banco %s. Se o banco %s também está no backup, a 0.0.60 tenta de novo depois dele; se ele não está no backup (ou não existe), inclua-o no job ou corrija o objeto na origem.", q(m[2]), q(m[1]), q(m[1]))
	}},
	{regexp.MustCompile("(?i)GTID_PURGED cannot be changed|\\b3546\\b"), func(m []string) string {
		return "O servidor de origem usa GTID e cada dump traz a linha SET @@GLOBAL.GTID_PURGED, que conflita quando mais de um banco é restaurado no mesmo servidor. Os agentes 0.0.60+ ignoram essa linha na restauração (atualize o agente)."
	}},
	{regexp.MustCompile("(?i)Access denied for user|\\(1045\\)|password authentication failed|Authentication failed"), func(m []string) string {
		return "O banco recusou o usuário ou a senha. Confira as credenciais no job (no modo contêiner, sem senha informada, o Coruja usa a do ambiente do contêiner, como MYSQL_ROOT_PASSWORD)."
	}},
	{regexp.MustCompile("(?i)contêiner \"?([^\" ]+)\"? não (encontrado|está em execução)"), func(m []string) string {
		return fmt.Sprintf("O contêiner %s não estava rodando (ou mudou de nome) na hora do backup. Confira com docker ps no agente e, se ele mudou de nome, atualize o job.", q(m[1]))
	}},
	{regexp.MustCompile("(?i)o Docker não está acessível"), func(m []string) string {
		return "O agente não alcança o Docker. No contêiner do agente, monte /var/run/docker.sock (o assistente de instalação mostra como)."
	}},
	// 0.0.100: a cota da nuvem cheia não é o disco do agente (antes caía na dica abaixo, "o disco encheu")
	{regexp.MustCompile("(?i)sem espaço na nuvem"), func(m []string) string {
		return "A conta de nuvem não tem espaço para este backup. O disco do agente não é o problema: o arquivo local foi concluído, conferido e continua no agente. Libere espaço na conta (apague backups antigos ou outros arquivos e esvazie a lixeira, que também ocupa a cota), reduza a retenção do job ou passe para incremental. Só reduzir a retenção não resolve a próxima execução: a limpeza dos backups antigos acontece depois de um envio bem-sucedido."
	}},
	{regexp.MustCompile("(?i)no space left on device|sem espaço|disk quota exceeded"), func(m []string) string {
		return "O disco encheu durante o backup. Libere espaço na pasta de backup do agente (ou no storage), reduza a retenção local ou passe os arquivos para incremental (full só uma vez por semana)."
	}},
	{regexp.MustCompile("(?i)o servidor NFS parou de responder|i/o timeout|deadline exceeded|tempo esgotado"), func(m []string) string {
		return "O storage parou de responder no meio da operação. Confira se ele está ligado e acessível pela rede do agente (e se não estava reiniciando ou sobrecarregado nessa hora)."
	}},
	{regexp.MustCompile("(?i)connection refused|no route to host|network is unreachable|não foi possível conectar|host is down"), func(m []string) string {
		return "Não houve conexão com o destino (serviço parado, firewall ou endereço errado). Teste a conexão pela tela do storage ou do job."
	}},
	{regexp.MustCompile("(?i)permission denied|permissão negada|NFS3ERR_ACCES|NFS3ERR_PERM|sem permissão"), func(m []string) string {
		return "Faltou permissão para gravar ou ler. No NFS, confira o \"Usuário que grava\" (UID/GID do dono da pasta) e o root_squash; em SMB/SFTP, as permissões da conta na pasta."
	}},
	{regexp.MustCompile("(?i)SHA-256 relido do destino difere|SHA-256 diferente"), func(m []string) string {
		return "O arquivo conferido não bate com o que foi gravado (corrompido no caminho ou no disco). O arquivo ruim foi descartado e os backups antigos foram preservados. Se repetir, verifique o disco e a rede do storage."
	}},
	{regexp.MustCompile("(?i)nada foi salvo: nenhuma das origens existe"), func(m []string) string {
		return "Todas as pastas de origem sumiram ou foram excluídas. Confira as origens do job (uma pasta movida ou renomeada fica de fora sem aviso a mais)."
	}},
	{regexp.MustCompile("(?i)AccessDenied|SignatureDoesNotMatch|InvalidAccessKeyId"), func(m []string) string {
		return "A nuvem recusou as credenciais (chave inválida, expirada ou sem permissão no bucket). Atualize o acesso do storage."
	}},
	{regexp.MustCompile("(?i)NoSuchBucket"), func(m []string) string {
		return "O bucket informado não existe (ou está em outra conta). Confira o bucket do storage."
	}},
	{regexp.MustCompile("(?i)agente (estava )?(desconectado|offline)|o agente não estava conectado"), func(m []string) string {
		return "O agente estava fora do ar no horário. Confira se o contêiner (ou o serviço) do agente está rodando e se ele alcança o Server."
	}},
}

func q(s string) string { return "“" + s + "”" }

// Hint devolve a orientação para o erro (vazio quando não há dica para ele). Num job com várias etapas, o erro junta
// os motivos de cada etapa: a dica de cada uma aparece na ordem, sem repetir, uma por linha.
func Hint(errText string) string {
	if strings.TrimSpace(errText) == "" {
		return ""
	}
	var out []string
	seen := map[string]bool{}
	// trechos: as etapas (‖) e os bancos (|) de um mesmo erro
	parts := strings.FieldsFunc(errText, func(r rune) bool { return r == '‖' || r == '|' })
	for _, part := range parts {
		for _, r := range rules {
			m := r.re.FindStringSubmatch(part)
			if m == nil {
				continue
			}
			h := r.hint(m)
			if !seen[h] {
				seen[h] = true
				out = append(out, h)
			}
			break // uma dica por trecho: a regra mais específica vem antes
		}
	}
	return strings.Join(out, "\n")
}
