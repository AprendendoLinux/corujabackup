// Package report monta e-mails (HTML e texto), mensagens de Telegram e o PDF A4 dos relatórios do Coruja Backup, a partir
// de dados já coletados (sem acesso a banco): fácil de testar e de pré-visualizar.
package report

import (
	"fmt"
	"strings"
	"time"
)

type Brand struct {
	Name     string
	Primary  string // #rrggbb
	Accent   string
	Bg       string
	Text     string
	Muted    string
	Border   string
	Ok       string
	Danger   string
	LogoPNG  []byte // PNG/JPEG/GIF usável em e-mail e PDF (nil = sem logo; usa o nome)
	LogoMIME string
	Version  string
	BaseURL  string // endereço público do sistema (para links); vazio = sem links
	// Créditos do rodapé (configuráveis em Aparência). CreditName vazio = sem créditos; CreditURL vazio = sem link.
	CreditLabel string
	CreditName  string
	CreditURL   string
}

// Credit devolve " - <rótulo> <nome>" (texto puro) ou "" quando os créditos estão desligados.
func (b Brand) Credit() string {
	if b.CreditName == "" {
		return ""
	}
	return " - " + strings.TrimSpace(b.CreditLabel+" "+b.CreditName)
}

func DefaultBrand() Brand {
	return Brand{Name: "Coruja Backup", Primary: "#111113", Accent: "#9a7413", Bg: "#f5f5f4", Text: "#0c0c0d", Muted: "#57575c", Border: "#e4e4e7", Ok: "#1a8a4c", Danger: "#c22f2f", Version: "0.0.8",
		CreditLabel: DefaultCreditLabel, CreditName: DefaultCreditName, CreditURL: DefaultCreditURL}
}

const (
	DefaultCreditLabel = "Desenvolvido por"
	DefaultCreditName  = "Henrique Fagundes"
	DefaultCreditURL   = "https://henrique.tec.br"
)

type RunRow struct {
	ID          int64
	Job         string
	Agent       string
	Kind        string // files | database
	Trigger     string
	Status      string // ok warning failed canceled missed running queued
	StartedAt   *time.Time
	FinishedAt  *time.Time
	Scheduled   *time.Time // horário agendado (as perdidas só têm este)
	BytesOut    int64
	Files       int64
	CloudStatus string // none ok failed
	CloudPath   string
	VerifiedBy  string
	Error       string
	Hint        string // o que fazer, a partir do erro (0.0.60)
	OutputName  string
	BackupKind  string   // full | incremental
	Dest        string   // storage em que o backup ficou ("nas-cpd › /volume1/backup")
	LogTail     []string // últimas linhas do log (detalhe no PDF do resumo)
	BytesSource int64    // tamanho dos dados de origem (antes da compactação)
	CopiesTotal int      // cópias em outros storages
	CopiesOK    int
	Detail      *RunDetail // bancos, pastas, roteador e garantias (lidos do log); nil = sem detalhe
	Steps       []RunRow   // as etapas, num job com várias etapas
}

type JobRow struct {
	Name    string
	Agent   string
	Kind    string
	Enabled bool
	Last    *RunRow
	NextRun *time.Time
}

type AgentRow struct {
	Name     string
	Online   bool
	LastSeen *time.Time
	Version  string
	Revoked  bool
}

type CloudRow struct {
	Name    string
	Type    string
	Account string
	Status  string
	Total   int64
	Used    int64
	Err     string
}

type Counts struct{ OK, Warning, Failed, Missed, Running int }

type Daily struct {
	Brand
	Loc       *time.Location
	Generated time.Time
	From, To  time.Time
	Overall   string // ok | warn | fail
	Counts    Counts
	Jobs      []JobRow
	Runs      []RunRow
	Agents    []AgentRow
	Clouds    []CloudRow
	Attention []string
	History   []DayStat // últimos 14 dias, para o gráfico do PDF
	// Cycle: resumo da estratégia (um ciclo entre dois horários de resumo), em vez do relatório das últimas 24 h
	Cycle bool
	// Label: o nome do resumo (vazio = todos os servidores); Scoped: o resumo cobre só alguns servidores/roteadores
	Label  string
	Scoped bool
	// Freq: daily | weekly | monthly (0.0.85). No semanal e no mensal o e-mail soma as execuções de cada job.
	Freq string
	// compact: resumo grande demais para o e-mail; os bancos sem ressalva aparecem só pelo nome
	compact bool
	// o que vai anexado (aparece no fim do e-mail)
	AttachPDF, AttachLogs bool
}

// RunEvent é a notificação de uma execução (falha, aviso ou sucesso).
type RunEvent struct {
	Brand
	Loc *time.Location
	Run RunRow
	// History: as últimas execuções do mesmo job (a mais antiga primeiro, incluindo esta), para o gráfico
	History []RunRow
	// o que vai anexado (aparece no fim do e-mail)
	AttachPDF, AttachLog bool
	// Next: a próxima execução agendada do job (nil = sem agenda, job desligado ou agente pausado); NextKind: "full",
	// "incremental" ou "" (banco, MikroTik ou job sem incremental). Now: a hora do envio (zero = agora). 0.0.78
	Next      *time.Time
	NextKind  string
	Now       time.Time
	inSummary bool // parte do resumo consolidado (as imagens levam o id da execução)
	compact   bool // resumo grande: bancos sem ressalva só pelo nome
}

func (e RunEvent) attachNote() string {
	switch {
	case e.AttachPDF && e.AttachLog:
		return "Em anexo: este relatório em PDF, para guardar ou imprimir, e o log técnico completo da execução (arquivo .log)."
	case e.AttachPDF:
		return "Em anexo: este relatório em PDF, para guardar ou imprimir."
	case e.AttachLog:
		return "Em anexo: o log técnico completo da execução (arquivo .log)."
	}
	return ""
}

type AgentEvent struct {
	Brand
	Loc     *time.Location
	Agent   AgentRow
	Minutes int
	// Back: o agente voltou a dar sinal (0.0.85); Since é quando ele parou (o último sinal antes de cair)
	Back  bool
	Since *time.Time
}

var statusPT = map[string]string{"ok": "Sucesso", "warning": "Com avisos", "failed": "Falhou", "canceled": "Cancelado", "missed": "Perdido", "skipped": "Pulada", "running": "Executando", "queued": "Na fila"}

func StatusLabel(s string) string {
	if v, ok := statusPT[s]; ok {
		return v
	}
	return s
}

func StatusIcon(s string) string {
	switch s {
	case "ok":
		return "🟢"
	case "warning":
		return "🟡"
	case "failed", "missed":
		return "🔴"
	case "skipped":
		return "↷"
	}
	return "⚪"
}

func (b Brand) statusColor(s string) string {
	switch s {
	case "ok":
		return b.Ok
	case "warning":
		return b.Accent
	case "failed", "missed":
		return b.Danger
	}
	return b.Muted
}

func (d Daily) loc() *time.Location {
	if d.Loc != nil {
		return d.Loc
	}
	return time.UTC
}

func fmtTime(t *time.Time, loc *time.Location) string {
	if t == nil {
		return "—"
	}
	return t.In(loc).Format("02/01/2006 15:04")
}

func fmtDur(a, b *time.Time) string {
	if a == nil || b == nil {
		return "—"
	}
	s := int(b.Sub(*a).Round(time.Second).Seconds())
	if s < 0 {
		s = 0
	}
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dmin %ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %dmin", s/3600, s%3600/60)
}

func FmtBytes(n int64) string {
	if n <= 0 {
		return "—"
	}
	const u = 1024.0
	v, i := float64(n), 0
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	for v >= u && i < len(units)-1 {
		v /= u
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func (d Daily) OverallLabel() string {
	switch d.Overall {
	case "fail":
		if d.Counts.Failed+d.Counts.Missed == 0 {
			return "Atenção: há um alerta"
		}
		return "Atenção: há falhas"
	case "warn":
		return "Concluído com avisos"
	}
	return "Tudo certo"
}

func (d Daily) overallColor() string {
	switch d.Overall {
	case "fail":
		return d.Danger
	case "warn":
		return d.Accent
	}
	return d.Ok
}

// Aggregated diz se o resumo soma as execuções por job (o semanal e o mensal).
func (d Daily) Aggregated() bool { return d.Freq == "weekly" || d.Freq == "monthly" }

// freqName é o nome do resumo pela frequência ("Resumo semanal dos backups").
func (d Daily) freqName() string {
	switch d.Freq {
	case "weekly":
		return "Resumo semanal dos backups"
	case "monthly":
		return "Resumo mensal dos backups"
	}
	return "Resumo dos backups"
}

func (d Daily) Subject() string {
	icon := map[string]string{"ok": "🟢", "warn": "🟡", "fail": "🔴"}[d.Overall]
	if d.Cycle {
		lbl := ""
		if d.Label != "" {
			lbl = d.Label + " · "
		}
		when := d.To.In(d.loc()).Format("02/01/2006 15:04")
		if d.Aggregated() {
			when = d.From.In(d.loc()).Format("02/01") + " a " + d.To.In(d.loc()).Format("02/01/2006")
		}
		return fmt.Sprintf("%s %s · %s%s · %s", icon, d.freqName(), lbl, when, d.OverallLabel())
	}
	return fmt.Sprintf("%s Relatório de backup · %s · %s", icon, d.Generated.In(d.loc()).Format("02/01/2006"), d.OverallLabel())
}

func (e RunEvent) loc() *time.Location {
	if e.Loc != nil {
		return e.Loc
	}
	return time.UTC
}

func (e RunEvent) Subject() string {
	r := e.Run
	return fmt.Sprintf("%s %s: %s em %s", StatusIcon(r.Status), StatusLabel(r.Status), r.Job, r.Agent)
}

func (e AgentEvent) Subject() string {
	if e.Back {
		return fmt.Sprintf("🟢 Agente voltou: %s", e.Agent.Name)
	}
	return fmt.Sprintf("🔴 Agente offline: %s", e.Agent.Name)
}

// Downtime é quanto tempo o agente ficou sem sinal (do último sinal antes de cair até voltar).
func (e AgentEvent) Downtime() string {
	if e.Since == nil || e.Agent.LastSeen == nil || !e.Agent.LastSeen.After(*e.Since) {
		return ""
	}
	return FmtDuration(e.Agent.LastSeen.Sub(*e.Since))
}

func link(base, path string) string {
	base = strings.TrimRight(base, "/")
	if base == "" {
		return ""
	}
	return base + path
}

var timeUTC = time.UTC
