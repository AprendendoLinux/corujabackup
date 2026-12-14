package report

import (
	"fmt"
	"html"
	"strings"
)

func (d Daily) Text() string {
	loc, c := d.loc(), d.Counts
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n%s\n%s · período: %s\n\n", d.Subject(), strings.Repeat("=", 48), d.Title(), d.Period())
	fmt.Fprintf(&sb, "RESUMO\nJobs processados: %d · Sucesso: %d · Com avisos: %d · Falhas: %d · Em andamento: %d\n", c.Total(), c.OK, c.Warning, c.Failed+c.Missed, c.Running)
	if r := c.SuccessRate(); r >= 0 {
		fmt.Fprintf(&sb, "Taxa de sucesso: %.0f%%\n", r*100)
	}
	fmt.Fprintf(&sb, "Tempo total de processamento: %s · Da 1ª à última execução: %s\n", FmtDuration(d.TotalDuration()), FmtDuration(d.Wall()))
	if len(d.Attention) > 0 {
		sb.WriteString("\nPRECISA DE ATENÇÃO\n")
		for _, a := range d.Attention {
			sb.WriteString(" - " + a + "\n")
		}
	}
	sb.WriteString("\nEXECUÇÕES\n")
	if len(d.Runs) == 0 {
		sb.WriteString(" (nenhuma neste período)\n")
	}
	for _, r := range d.Runs {
		start := r.StartedAt
		if start == nil {
			start = r.Scheduled
		}
		fmt.Fprintf(&sb, " - %s (%s): %s · %s · %s · %s", r.Job, r.Agent, StatusLabel(r.Status), r.KindLabel(), fmtTime(start, loc), FmtDuration(r.Duration()))
		if r.BytesOut > 0 {
			sb.WriteString(" · " + FmtBytes(r.BytesOut))
		}
		sb.WriteString("\n")
		if r.Error != "" && r.Status != "ok" {
			sb.WriteString("     " + clip(r.Error, 300) + "\n")
			if r.Hint != "" {
				sb.WriteString("     O que fazer: " + strings.ReplaceAll(clip(r.Hint, 300), "\n", "\n     ") + "\n")
			}
		}
	}
	if n := d.attachNote(); n != "" {
		sb.WriteString("\n" + n + "\n")
	}
	credit := d.Brand.Credit()
	if credit != "" && d.Brand.CreditURL != "" {
		credit += " (" + d.Brand.CreditURL + ")"
	}
	fmt.Fprintf(&sb, "\n%s - Versão %s%s\n", d.Name, d.Version, credit)
	return sb.String()
}

const tgLimit = 3800 // abaixo do limite de 4096 caracteres do Telegram

func h(s string) string { return html.EscapeString(s) }

// Telegram devolve o resumo em HTML do Telegram: direto, sem a lista de todos os jobs. As falhas aparecem destacadas,
// cada uma com uma linha de motivo. Fica abaixo do limite de tamanho do Telegram.
func (d Daily) Telegram() string {
	loc, c := d.loc(), d.Counts
	var sb strings.Builder
	icon := map[string]string{"ok": "🟢", "warn": "🟡", "fail": "🔴"}[d.Overall]
	fmt.Fprintf(&sb, "%s <b>%s · %s</b>\n", icon, h(d.Name), h(d.Title()))
	if d.Cycle {
		fmt.Fprintf(&sb, "%s · ciclo desde %s\n", h(d.To.In(loc).Format("02/01/2006 15:04")), h(d.From.In(loc).Format("02/01 15:04")))
	} else {
		fmt.Fprintf(&sb, "%s · últimas 24 h\n", h(d.Generated.In(loc).Format("02/01/2006 15:04")))
	}
	fmt.Fprintf(&sb, "Status geral: <b>%s</b>\n\n", h(d.OverallLabel()))
	fmt.Fprintf(&sb, "📦 %d job(s) · ✅ %d · ⚠️ %d · ❌ %d", c.Total(), c.OK, c.Warning, c.Failed+c.Missed)
	if c.Running > 0 {
		fmt.Fprintf(&sb, " · ⏳ %d", c.Running)
	}
	sb.WriteString("\n")
	if t := d.TotalDuration(); t > 0 {
		fmt.Fprintf(&sb, "⏱ %s de processamento\n", h(FmtDuration(t)))
	}
	var bad []RunRow
	for _, r := range d.Runs {
		if r.Status == "failed" || r.Status == "missed" || r.Status == "warning" {
			bad = append(bad, r)
		}
	}
	if len(bad) > 0 {
		sb.WriteString("\n<b>Precisam de atenção</b>\n")
		for i, r := range bad {
			line := fmt.Sprintf("%s <b>%s</b> (%s)", StatusIcon(r.Status), h(r.Job), h(r.Agent))
			if r.Error != "" {
				line += ": " + h(clip(r.Error, 140))
			} else {
				line += ": " + h(strings.ToLower(StatusLabel(r.Status)))
			}
			if sb.Len()+len(line) > tgLimit {
				fmt.Fprintf(&sb, "… e mais %d\n", len(bad)-i)
				break
			}
			sb.WriteString(line + "\n")
		}
	}
	for _, a := range d.Agents {
		if !a.Revoked && !a.Online && a.LastSeen != nil {
			line := "🔌 Agente <b>" + h(a.Name) + "</b> offline desde " + h(a.LastSeen.In(loc).Format("02/01 15:04"))
			if sb.Len()+len(line) > tgLimit {
				break
			}
			sb.WriteString(line + "\n")
		}
	}
	if u := link(d.BaseURL, "/#/historico"); u != "" && sb.Len()+len(u) < tgLimit {
		sb.WriteString("\n" + u)
	}
	return sb.String()
}

// Telegram devolve o aviso de uma execução: uma mensagem curta, com o motivo quando não deu certo.
func (e RunEvent) Telegram() string {
	r, loc := e.Run, e.loc()
	what := map[string]string{"ok": "Backup concluído", "warning": "Backup com avisos", "failed": "Falha no backup", "missed": "Backup perdido (não rodou)", "canceled": "Backup cancelado", "skipped": "Execução pulada (a anterior ainda rodava)"}[r.Status]
	if what == "" {
		what = StatusLabel(r.Status)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s <b>%s · %s</b>\n<b>%s</b> · %s\n", StatusIcon(r.Status), h(e.Name), h(what), h(r.Job), h(r.Agent))
	start := r.StartedAt
	if start == nil {
		start = r.Scheduled
	}
	parts := []string{fmtTime(start, loc)}
	if d := r.Duration(); d > 0 {
		parts = append(parts, FmtDuration(d))
	}
	if r.BytesOut > 0 {
		parts = append(parts, FmtBytes(r.BytesOut))
	}
	if k := r.KindLabel(); k != "—" {
		parts = append(parts, k)
	}
	sb.WriteString(h(strings.Join(parts, " · ")))
	switch r.CloudStatus {
	case "ok":
		sb.WriteString("\n☁ " + h(firstNonEmpty(r.Dest, "storage")) + ": conferido")
	case "failed":
		sb.WriteString("\n☁ " + h(firstNonEmpty(r.Dest, "storage")) + ": <b>o envio falhou</b>")
	}
	if r.Error != "" && r.Status != "ok" {
		sb.WriteString("\n\nMotivo: <code>" + h(clip(r.Error, 500)) + "</code>")
		if r.Hint != "" {
			sb.WriteString("\n\n💡 <b>O que fazer:</b> " + h(clip(r.Hint, 500)))
		}
	}
	if u := link(e.BaseURL, "/#/historico"); u != "" {
		sb.WriteString("\n" + u)
	}
	return sb.String()
}

func (e RunEvent) Text() string {
	r, loc := e.Run, e.loc()
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n%s · %s\n%s\n\n", strings.ToUpper(e.Headline()), r.Job, r.Agent, capitalize(e.When()))
	if lead := e.Lead(); lead != "" {
		sb.WriteString(lead + "\n\n")
	}
	for _, t := range e.tiles() {
		fmt.Fprintf(&sb, "%s: %s (%s)\n", t.label, t.value, t.sub)
	}
	if r.Error != "" && r.Status != "ok" {
		sb.WriteString("\nO que aconteceu: " + r.Error + "\n")
		if r.Hint != "" {
			sb.WriteString("O que fazer: " + r.Hint + "\n")
		}
	}
	if g := e.guarantees(); len(g) > 0 {
		sb.WriteString("\nO que foi garantido:\n")
		for _, it := range g {
			m := "[ok]"
			if !it.ok {
				m = "[X]"
			}
			fmt.Fprintf(&sb, "  %s %s\n", m, it.title)
		}
	}
	if r.CloudStatus == "ok" && r.VerifiedBy != "" && len(r.Steps) == 0 {
		fmt.Fprintf(&sb, "  Storage: %s, conferido (%s)\n", firstNonEmpty(r.Dest, "enviado"), r.VerifiedBy)
	}
	if len(r.Steps) > 0 {
		sb.WriteString("\nEtapas:\n")
		for _, st := range r.Steps {
			fmt.Fprintf(&sb, "  %s: %s · %s · %s · %s\n", e.StepName(st), StatusLabel(st.Status), timeRange(st, loc), FmtDuration(st.Duration()), FmtBytes(st.BytesOut))
		}
	}
	for _, u := range e.units() {
		d := detailOf(u)
		if !d.HasDBs() {
			continue
		}
		saved, total, tested, ok := d.DBCounts()
		fmt.Fprintf(&sb, "\nBancos de dados (%s): %d de %d salvos", e.StepName(u), saved, total)
		if tested > 0 {
			fmt.Fprintf(&sb, ", %d restaurados no teste", ok)
		}
		sb.WriteString("\n")
		for _, x := range d.DBs {
			st := "salvo"
			if !x.Saved {
				st = "NÃO SALVO"
			}
			if x.Restore == "ok" || x.Restore == "retry" {
				st += ", restauração conferida"
			} else if x.Restore == "failed" {
				st += ", restauração FALHOU"
			}
			fmt.Fprintf(&sb, "  %s: %s, %s tabela(s), %s\n", x.Name, FmtBytes(x.Bytes), tablesOf(x), st)
		}
	}
	if n := e.attachNote(); n != "" {
		sb.WriteString("\n" + n + "\n")
	}
	return sb.String() + fmt.Sprintf("\n%s - Versão %s%s\n", e.Name, e.Version, e.Brand.Credit())
}

func (e AgentEvent) Telegram() string {
	loc := e.Loc
	if loc == nil {
		loc = timeUTC
	}
	return fmt.Sprintf("<b>🔴 Agente offline</b>\n<b>%s</b> sem sinal há mais de %d min\nVisto por último: %s", h(e.Agent.Name), e.Minutes, h(fmtTime(e.Agent.LastSeen, loc)))
}

func (e AgentEvent) Text() string {
	loc := e.Loc
	if loc == nil {
		loc = timeUTC
	}
	return fmt.Sprintf("%s\n\nO agente %s não dá sinal há mais de %d minutos.\nVisto por último: %s\n\n%s - Versão %s\n", e.Subject(), e.Agent.Name, e.Minutes, fmtTime(e.Agent.LastSeen, loc), e.Name, e.Version)
}
