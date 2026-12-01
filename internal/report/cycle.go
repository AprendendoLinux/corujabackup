package report

import (
	"fmt"
	"time"
)

// Image é uma imagem embutida no e-mail (referenciada no HTML por "cid:<CID>").
type Image struct {
	CID  string
	MIME string
	Data []byte
}

// Images devolve os gráficos do e-mail do relatório (rosca dos estados e histórico por dia).
func (d Daily) Images() []Image {
	out := []Image{{CID: "grafico-estados", MIME: "image/png", Data: DonutPNG(d.Counts, d.Brand, 150)}}
	if len(d.History) > 0 {
		out = append(out, Image{CID: "grafico-historico", MIME: "image/png", Data: HistoryPNG(d.History, d.Brand, 592, 170)})
	}
	return out
}

// TotalDuration soma a duração das execuções que terminaram.
func (d Daily) TotalDuration() time.Duration {
	var t time.Duration
	for _, r := range d.Runs {
		if r.StartedAt != nil && r.FinishedAt != nil && r.FinishedAt.After(*r.StartedAt) {
			t += r.FinishedAt.Sub(*r.StartedAt)
		}
	}
	return t
}

// Wall é o tempo do começo da primeira execução ao fim da última (quanto durou a janela de backup).
func (d Daily) Wall() time.Duration {
	var first, last *time.Time
	for _, r := range d.Runs {
		if r.StartedAt != nil && (first == nil || r.StartedAt.Before(*first)) {
			first = r.StartedAt
		}
		if r.FinishedAt != nil && (last == nil || r.FinishedAt.After(*last)) {
			last = r.FinishedAt
		}
	}
	if first == nil || last == nil || !last.After(*first) {
		return 0
	}
	return last.Sub(*first)
}

// FmtDuration escreve uma duração de forma curta ("1h 05min", "7min 12s", "45s").
func FmtDuration(t time.Duration) string {
	if t <= 0 {
		return "—"
	}
	s := int(t.Round(time.Second).Seconds())
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dmin %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dmin", s/3600, s%3600/60)
}

// Title é o título do relatório.
func (d Daily) Title() string {
	if d.Cycle {
		return "Resumo dos backups"
	}
	return "Relatório diário de backup"
}

// PeriodTag é o rótulo curto do período ("ciclo" ou "24 h").
func (d Daily) PeriodTag() string {
	if d.Cycle {
		return "ciclo"
	}
	return "24 h"
}

// Period descreve o intervalo coberto.
func (d Daily) Period() string {
	loc := d.loc()
	return fmt.Sprintf("%s a %s", d.From.In(loc).Format("02/01/2006 15:04"), d.To.In(loc).Format("02/01/2006 15:04"))
}

// KindLabel descreve o tipo do backup da execução.
func (r RunRow) KindLabel() string {
	switch {
	case r.Kind == "database":
		return "Banco"
	case r.Kind == "mikrotik":
		return "MikroTik"
	case r.Kind == "group":
		return "Várias etapas"
	case r.BackupKind == "incremental":
		return "Incremental"
	case r.Status == "ok" || r.Status == "warning":
		return "Full"
	}
	return "—"
}

// Duration é a duração da execução (0 se não terminou).
func (r RunRow) Duration() time.Duration {
	if r.StartedAt == nil || r.FinishedAt == nil || !r.FinishedAt.After(*r.StartedAt) {
		return 0
	}
	return r.FinishedAt.Sub(*r.StartedAt)
}

func (d Daily) attachNote() string {
	switch {
	case d.AttachPDF && d.AttachLogs:
		return "Em anexo: o relatório completo em PDF e os logs das execuções."
	case d.AttachPDF:
		return "Em anexo: o relatório completo em PDF."
	case d.AttachLogs:
		return "Em anexo: os logs das execuções."
	}
	return ""
}
