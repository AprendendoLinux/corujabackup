package report

import (
	"fmt"
	"html"
	"strings"
)

var esc = html.EscapeString

const font = "Inter,-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif"

const mono = "ui-monospace,SFMono-Regular,Menlo,Consolas,'Liberation Mono',monospace"

// statusGlyph é o símbolo do estado no selo do topo do e-mail.
func statusGlyph(kind string) string {
	switch kind {
	case "ok":
		return "✓"
	case "warning", "warn":
		return "!"
	case "failed", "fail", "missed", "offline":
		return "✕"
	}
	return "•"
}

// shell monta o invólucro HTML do e-mail (tabelas + CSS inline, compatível com clientes de e-mail). A logo vai por CID
// ("cid:logo") quando houver. O topo é claro (faixa fina da cor do tema, logo e nome); quando há estado (banner), ele
// abre o corpo num bloco com o símbolo, o rótulo e a cor do estado.
func shell(b Brand, title, banner, bannerColor, body string, hasLogo bool) string {
	return shellKind(b, title, banner, bannerColor, "", body, hasLogo)
}

func shellKind(b Brand, title, banner, bannerColor, kind, body string, hasLogo bool) string {
	logo := ""
	if hasLogo {
		logo = fmt.Sprintf(`<td style="padding-right:12px;vertical-align:middle"><img src="cid:logo" alt="" height="36" style="display:block;height:36px;max-width:160px;border:0"></td>`)
	}
	head := fmt.Sprintf(`<table role="presentation" cellpadding="0" cellspacing="0"><tr>%s<td style="vertical-align:middle;font-size:17px;font-weight:700;color:%s;letter-spacing:-0.2px">%s</td></tr></table>`, logo, b.Text, esc(b.Name))
	var sb strings.Builder
	fmt.Fprintf(&sb, `<!doctype html><html lang="pt-BR"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light"><title>%s</title></head>`, esc(title))
	fmt.Fprintf(&sb, `<body style="margin:0;padding:0;background:%s;font-family:%s;color:%s;-webkit-font-smoothing:antialiased">`, b.Bg, font, b.Text)
	fmt.Fprintf(&sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:%s"><tr><td align="center" style="padding:32px 12px">`, b.Bg)
	fmt.Fprintf(&sb, `<table role="presentation" width="640" cellpadding="0" cellspacing="0" style="width:100%%;max-width:640px;background:#ffffff;border:1px solid %s;border-radius:16px;overflow:hidden">`, b.Border)
	fmt.Fprintf(&sb, `<tr><td style="height:4px;line-height:4px;font-size:0;background:%s">&nbsp;</td></tr>`, b.Primary)
	fmt.Fprintf(&sb, `<tr><td style="padding:20px 28px;border-bottom:1px solid %s">%s</td></tr>`, b.Border, head)
	if banner != "" {
		glyph := ""
		if kind != "" {
			glyph = fmt.Sprintf(`<td width="34" style="vertical-align:middle;padding-right:12px"><div style="width:30px;height:30px;line-height:30px;border-radius:15px;background:%s;color:#ffffff;text-align:center;font-size:16px;font-weight:700">%s</div></td>`, bannerColor, statusGlyph(kind))
		}
		fmt.Fprintf(&sb, `<tr><td style="padding:24px 28px 0"><table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:%s;border-radius:12px"><tr><td style="padding:14px 16px"><table role="presentation" cellpadding="0" cellspacing="0"><tr>%s<td style="vertical-align:middle;font-size:15px;font-weight:700;color:%s">%s</td></tr></table></td></tr></table></td></tr>`,
			mix(bannerColor, "#ffffff", 0.9), glyph, mix(bannerColor, "#000000", 0.25), esc(banner))
	}
	fmt.Fprintf(&sb, `<tr><td style="padding:20px 28px 28px;font-size:14px;line-height:1.55">%s</td></tr>`, body)
	sb.WriteString(`</table>`)
	fmt.Fprintf(&sb, `<table role="presentation" width="640" cellpadding="0" cellspacing="0" style="width:100%%;max-width:640px"><tr><td style="padding:18px 28px 0;font-size:12px;line-height:1.5;color:%s;text-align:center">%s - Versão %s%s</td></tr></table>`,
		b.Muted, esc(b.Name), esc(b.Version), creditHTML(b))
	sb.WriteString(`</td></tr></table></body></html>`)
	return sb.String()
}

func badge(b Brand, status string) string {
	c := b.statusColor(status)
	return fmt.Sprintf(`<span style="display:inline-block;background:%s;color:%s;border-radius:999px;padding:3px 10px;font-size:12px;font-weight:600;white-space:nowrap">%s</span>`, mix(c, "#ffffff", 0.86), mix(c, "#000000", 0.3), esc(StatusLabel(status)))
}

func kv(b Brand, k, v string) string {
	return fmt.Sprintf(`<tr><td style="padding:10px 0;color:%s;width:130px;vertical-align:top;border-bottom:1px solid %s">%s</td><td style="padding:10px 0;font-weight:500;border-bottom:1px solid %s">%s</td></tr>`, b.Muted, b.Border, esc(k), b.Border, v)
}

func th(b Brand, s string) string {
	return fmt.Sprintf(`<th align="left" style="padding:8px 10px;font-size:11px;font-weight:600;text-transform:uppercase;letter-spacing:0.4px;color:%s;background:%s;white-space:nowrap">%s</th>`, b.Muted, mix(b.Bg, "#ffffff", 0.4), esc(s))
}

func td(b Brand, s string) string {
	return fmt.Sprintf(`<td style="padding:10px;border-bottom:1px solid %s;vertical-align:top">%s</td>`, b.Border, s)
}

func h2(b Brand, s string) string {
	return fmt.Sprintf(`<h2 style="font-size:15px;font-weight:700;letter-spacing:-0.1px;margin:28px 0 10px;color:%s">%s</h2>`, b.Text, esc(s))
}

// metric é um indicador do resumo (valor grande e rótulo), num cartão de fundo suave.
func metric(b Brand, value, label, color string) string {
	return fmt.Sprintf(`<td width="25%%" style="padding:4px"><div style="background:%s;border-radius:12px;padding:14px 10px;text-align:center">`+
		`<div style="font-size:20px;font-weight:700;color:%s;line-height:1.2;letter-spacing:-0.3px">%s</div><div style="font-size:11px;color:%s;margin-top:4px;line-height:1.3">%s</div></div></td>`,
		mix(b.Bg, "#ffffff", 0.45), color, esc(value), b.Muted, esc(label))
}

// note é a caixa dos anexos; button, o link principal.
func note(b Brand, n string) string {
	return fmt.Sprintf(`<div style="margin:24px 0 0;padding:12px 14px;background:%s;border-radius:10px;font-size:13px;color:%s"><b>Anexos.</b> %s</div>`, mix(b.Bg, "#ffffff", 0.45), b.Text, esc(n))
}

func button(b Brand, url, label string) string {
	return fmt.Sprintf(`<table role="presentation" cellpadding="0" cellspacing="0" style="margin:20px 0 0"><tr><td style="background:%s;border-radius:10px"><a href="%s" target="_blank" rel="noopener noreferrer" style="display:inline-block;padding:11px 20px;color:%s;font-size:14px;font-weight:600;text-decoration:none">%s</a></td></tr></table>`,
		b.Primary, esc(url), inkOn(b.Primary), esc(label))
}

func pct(n, total int) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", float64(n)/float64(total)*100)
}

func (d Daily) HTML() string {
	b, loc, c := d.Brand, d.loc(), d.Counts
	var sb strings.Builder
	fmt.Fprintf(&sb, `<h1 style="font-size:22px;font-weight:700;letter-spacing:-0.4px;margin:0 0 4px;color:%s">%s</h1>`, b.Text, esc(d.Title()))
	fmt.Fprintf(&sb, `<p style="margin:0 0 6px;color:%s">Execuções de %s · gerado em %s</p>`, b.Muted, esc(d.Period()), d.Generated.In(loc).Format("02/01/2006 às 15:04"))

	// resumo executivo
	sb.WriteString(h2(b, "Resumo executivo"))
	total, fail := c.Total(), c.Failed+c.Missed
	rate := "—"
	if r := c.SuccessRate(); r >= 0 {
		rate = fmt.Sprintf("%.0f%%", r*100)
	}
	failColor, warnColor, runColor := b.Muted, b.Muted, b.Muted
	if fail > 0 {
		failColor = b.Danger
	}
	if c.Warning > 0 {
		warnColor = b.Accent
	}
	if c.Running > 0 {
		runColor = b.Text
	}
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr>`)
	sb.WriteString(metric(b, fmt.Sprint(total), "jobs processados", b.Text) + metric(b, fmt.Sprint(c.OK), "concluídos com sucesso", b.Ok) +
		metric(b, fmt.Sprint(c.Warning), "com avisos", warnColor) + metric(b, fmt.Sprint(fail), "com falha", failColor))
	sb.WriteString(`</tr><tr>`)
	sb.WriteString(metric(b, fmt.Sprint(c.Running), "em andamento ou na fila", runColor) + metric(b, rate, "taxa de sucesso", b.Text) +
		metric(b, FmtDuration(d.TotalDuration()), "tempo total de processamento", b.Text) + metric(b, FmtDuration(d.Wall()), "da 1ª à última execução", b.Text))
	sb.WriteString(`</tr></table>`)

	// gráficos: estados (rosca + legenda) e histórico
	if total > 0 {
		sb.WriteString(h2(b, "Distribuição por estado"))
		sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr>`)
		sb.WriteString(`<td width="160" valign="middle" style="padding:4px 8px 4px 0"><img src="cid:grafico-estados" width="150" height="150" alt="Distribuição por estado" style="display:block;border:0"></td><td valign="middle"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="font-size:13px">`)
		for _, it := range []struct {
			n          int
			label, col string
		}{{c.OK, "Sucesso", stGood}, {c.Warning, "Com avisos", stWarn}, {c.Failed, "Falha", stCritical}, {c.Missed, "Perdido (não rodou)", stSerious}, {c.Running, "Em andamento ou na fila", "#9c9c9c"}} {
			if it.n == 0 {
				continue
			}
			fmt.Fprintf(&sb, `<tr><td style="padding:5px 0;width:18px"><span style="display:inline-block;width:11px;height:11px;border-radius:3px;background:%s"></span></td><td style="padding:5px 0">%s</td><td align="right" style="padding:5px 0;font-weight:700">%d</td><td align="right" style="padding:5px 0 5px 10px;color:%s;width:48px">%s</td></tr>`,
				it.col, esc(it.label), it.n, b.Muted, pct(it.n, total))
		}
		sb.WriteString(`</table></td></tr></table>`)
	}
	if len(d.History) > 0 {
		sb.WriteString(h2(b, fmt.Sprintf("Execuções nos últimos %d dias", len(d.History))))
		sb.WriteString(`<img src="cid:grafico-historico" width="592" alt="Execuções por dia" style="display:block;width:100%;max-width:592px;height:auto;border:0">`)
		fmt.Fprintf(&sb, `<p style="margin:6px 0 0;font-size:12px;color:%s"><span style="color:%s">■</span> sucesso &nbsp; <span style="color:%s">■</span> com avisos &nbsp; <span style="color:%s">■</span> falha &nbsp; <span style="color:%s">■</span> perdido</p>`,
			b.Muted, stGood, stWarn, stCritical, stSerious)
	}

	if len(d.Attention) > 0 {
		sb.WriteString(h2(b, "Precisa de atenção"))
		fmt.Fprintf(&sb, `<div style="background:%s;border-radius:12px;padding:12px 16px">`, mix(b.Danger, "#ffffff", 0.93))
		for _, a := range d.Attention {
			fmt.Fprintf(&sb, `<div style="margin:4px 0;color:%s"><span style="color:%s;font-weight:700">●</span>&nbsp; %s</div>`, b.Text, b.Danger, esc(a))
		}
		sb.WriteString(`</div>`)
	}

	// execuções do período
	sb.WriteString(h2(b, fmt.Sprintf("Execuções (%d)", len(d.Runs))))
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:13px"><tr>`)
	for _, hh := range []string{"Job", "Tipo", "Estado", "Início", "Duração", "Tamanho"} {
		sb.WriteString(th(b, hh))
	}
	sb.WriteString(`</tr>`)
	if len(d.Runs) == 0 {
		fmt.Fprintf(&sb, `<tr><td colspan="6" style="padding:14px;color:%s;text-align:center">Nenhuma execução neste período.</td></tr>`, b.Muted)
	}
	for _, r := range d.Runs {
		name := fmt.Sprintf(`<b>%s</b><div style="font-size:12px;color:%s">%s</div>`, esc(r.Job), b.Muted, esc(r.Agent))
		if r.Dest != "" {
			name += fmt.Sprintf(`<div style="font-size:11px;color:%s">☁ %s</div>`, b.Muted, esc(r.Dest))
		}
		start := fmtTime(r.StartedAt, loc)
		if r.StartedAt == nil {
			start = fmtTime(r.Scheduled, loc)
		}
		sb.WriteString("<tr>" + td(b, name) + td(b, esc(r.KindLabel())) + td(b, badge(b, r.Status)) + td(b, esc(start)) + td(b, esc(FmtDuration(r.Duration()))) + td(b, esc(FmtBytes(r.BytesOut))) + "</tr>")
		if r.Error != "" && r.Status != "ok" {
			fmt.Fprintf(&sb, `<tr><td colspan="6" style="padding:0 10px 10px;border-bottom:1px solid %s"><div style="padding:8px 12px;background:%s;border-radius:8px;font-size:12px;color:%s">%s</div></td></tr>`,
				b.Border, mix(b.statusColor(r.Status), "#ffffff", 0.9), b.Text, esc(clip(r.Error, 400))+hintHTML(b, r.Hint))
		}
	}
	sb.WriteString(`</table>`)

	if len(d.Clouds) > 0 {
		sb.WriteString(h2(b, "Storages"))
		for _, cl := range d.Clouds {
			p := 0
			if cl.Total > 0 {
				p = int(float64(cl.Used) / float64(cl.Total) * 100)
			}
			color := b.Primary
			if p > 90 {
				color = b.Danger
			}
			line := fmt.Sprintf(`<b>%s</b> <span style="color:%s">%s</span>`, esc(cl.Name), b.Muted, esc(strings.TrimSpace(cl.Type+" "+cl.Account)))
			if cl.Status != "connected" {
				line += fmt.Sprintf(` <span style="color:%s">· %s</span>`, b.Danger, esc(firstNonEmpty(cl.Err, "com erro")))
			}
			sb.WriteString(`<div style="margin:6px 0">` + line)
			if cl.Total > 0 {
				fmt.Fprintf(&sb, `<div style="background:%s;border-radius:6px;height:8px;margin-top:6px"><div style="background:%s;width:%d%%;height:8px;border-radius:6px"></div></div><div style="font-size:12px;color:%s">%s de %s (%d%%)</div>`, b.Border, color, p, b.Muted, FmtBytes(cl.Used), FmtBytes(cl.Total), p)
			}
			sb.WriteString(`</div>`)
		}
	}
	if len(d.Agents) > 0 {
		sb.WriteString(h2(b, "Agentes"))
		sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:13px">`)
		for _, a := range d.Agents {
			st := fmt.Sprintf(`<span style="color:%s">● online</span>`, b.Ok)
			if a.Revoked {
				st = fmt.Sprintf(`<span style="color:%s">revogado</span>`, b.Muted)
			} else if !a.Online {
				st = fmt.Sprintf(`<span style="color:%s">○ offline (visto %s)</span>`, b.Danger, esc(fmtTime(a.LastSeen, loc)))
			}
			sb.WriteString("<tr>" + td(b, "<b>"+esc(a.Name)+"</b>") + td(b, st) + td(b, esc(a.Version)) + "</tr>")
		}
		sb.WriteString(`</table>`)
	}
	if n := d.attachNote(); n != "" {
		sb.WriteString(note(b, n))
	}
	if u := link(b.BaseURL, "/#/historico"); u != "" {
		sb.WriteString(button(b, u, "Abrir o histórico completo"))
	}
	return shellKind(b, d.Subject(), d.OverallLabel(), d.overallColor(), d.overallKind(), sb.String(), len(b.LogoPNG) > 0)
}

// clip corta um texto longo (sem partir caracteres).
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (e RunEvent) HTML() string {
	b, loc, r := e.Brand, e.loc(), e.Run
	var sb strings.Builder
	fmt.Fprintf(&sb, `<h1 style="font-size:22px;font-weight:700;letter-spacing:-0.4px;margin:0 0 4px;color:%s">%s</h1>`, b.Text, esc(r.Job))
	fmt.Fprintf(&sb, `<p style="margin:0 0 18px;color:%s">Agente %s · %s</p>`, b.Muted, esc(r.Agent), esc(r.KindLabel()))
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr>`)
	start := fmtTime(r.StartedAt, loc)
	if r.StartedAt == nil {
		start = fmtTime(r.Scheduled, loc)
	}
	sb.WriteString(metric(b, FmtDuration(r.Duration()), "duração", b.Text) + metric(b, FmtBytes(r.BytesOut), "tamanho", b.Text) +
		metric(b, fmtInt(r.Files), "itens", b.Text))
	sb.WriteString(`</tr></table>`)
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="font-size:14px;margin-top:14px">`)
	sb.WriteString(kv(b, "Início", esc(start)))
	sb.WriteString(kv(b, "Fim", esc(fmtTime(r.FinishedAt, loc))))
	if r.OutputName != "" {
		sb.WriteString(kv(b, "Arquivo", `<span style="font-family:monospace;font-size:12px">`+esc(r.OutputName)+`</span>`))
	}
	switch r.CloudStatus {
	case "ok":
		sb.WriteString(kv(b, "Storage", fmt.Sprintf(`<span style="color:%s">✔ %s · conferido (%s)</span>`, b.Ok, esc(firstNonEmpty(r.Dest, "enviado")), esc(r.VerifiedBy))))
	case "failed":
		sb.WriteString(kv(b, "Storage", fmt.Sprintf(`<span style="color:%s">✖ o envio para %s falhou</span>`, b.Danger, esc(firstNonEmpty(r.Dest, "o storage")))))
	}
	sb.WriteString(`</table>`)
	if r.Error != "" {
		fmt.Fprintf(&sb, `<div style="margin-top:18px;padding:14px 16px;background:%s;border-radius:12px;color:%s"><div style="font-weight:700;margin-bottom:4px">O que aconteceu</div>%s</div>`, mix(b.statusColor(r.Status), "#ffffff", 0.9), b.Text, esc(r.Error))
		if r.Hint != "" {
			fmt.Fprintf(&sb, `<div style="margin-top:10px;padding:14px 16px;background:%s;border-radius:12px;color:%s;border-left:4px solid %s"><div style="font-weight:700;margin-bottom:4px">O que fazer</div>%s</div>`, mix(b.Accent, "#ffffff", 0.88), b.Text, b.Accent, strings.ReplaceAll(esc(r.Hint), "\n", "<br><br>"))
		}
	}
	if len(r.LogTail) > 0 && r.Status != "ok" {
		sb.WriteString(h2(b, "Últimas linhas do log"))
		fmt.Fprintf(&sb, `<pre style="margin:0;padding:14px 16px;background:%s;color:%s;border-radius:12px;font-size:11.5px;line-height:1.6;white-space:pre-wrap;word-break:break-word;font-family:%s">%s</pre>`, logBg, logInk, mono, esc(strings.Join(r.LogTail, "\n")))
	}
	if n := e.attachNote(); n != "" {
		sb.WriteString(note(b, n))
	}
	if u := link(b.BaseURL, "/#/historico"); u != "" {
		sb.WriteString(button(b, u, "Ver o log completo"))
	}
	return shellKind(b, e.Subject(), StatusLabel(r.Status), b.statusColor(r.Status), r.Status, sb.String(), len(b.LogoPNG) > 0)
}

func (e AgentEvent) HTML() string {
	b, loc := e.Brand, e.Loc
	if loc == nil {
		loc = timeUTC
	}
	body := fmt.Sprintf(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="font-size:14px">%s%s%s</table><p style="color:%s">O agente não dá sinal há mais de %d minutos. Se a máquina dele estiver desligada ou sem rede, os backups agendados não vão rodar.</p>`,
		kv(b, "Agente", "<b>"+esc(e.Agent.Name)+"</b>"), kv(b, "Visto por último", esc(fmtTime(e.Agent.LastSeen, loc))), kv(b, "Versão do agente", esc(e.Agent.Version)), b.Muted, e.Minutes)
	return shellKind(b, e.Subject(), "Agente offline", b.Danger, "offline", body, len(b.LogoPNG) > 0)
}

// creditHTML monta os créditos do rodapé do e-mail (com link, se houver).
func creditHTML(b Brand) string {
	if b.CreditName == "" {
		return ""
	}
	name := esc(b.CreditName)
	if b.CreditURL != "" {
		name = fmt.Sprintf(`<a href="%s" target="_blank" rel="noopener noreferrer" style="color:%s;font-weight:600">%s</a>`, esc(b.CreditURL), b.Primary, name)
	}
	return " - " + strings.TrimSpace(esc(b.CreditLabel)+" "+name)
}

// Notice monta um e-mail curto (teste do remetente, código de verificação) com a identidade visual do tema: logo
// ("cid:logo", quando houver), cores e rodapé. body já é HTML.
func Notice(b Brand, title, body string) string {
	inner := fmt.Sprintf(`<h1 style="margin:0 0 12px;font-size:20px;font-weight:700;letter-spacing:-0.3px;color:%s">%s</h1>%s`, b.Text, esc(title), body)
	return shell(b, title, "", "", inner, len(b.LogoPNG) > 0)
}

// fmtInt escreve um inteiro com separador de milhar (159.019).
func fmtInt[T ~int | ~int64](n T) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

// hintHTML é a orientação curta abaixo do erro numa linha da tabela (0.0.60).
func hintHTML(b Brand, hint string) string {
	if hint == "" {
		return ""
	}
	return fmt.Sprintf(`<div style="margin-top:6px;color:%s"><b>O que fazer:</b> %s</div>`, b.Text, strings.ReplaceAll(esc(clip(hint, 400)), "\n", "<br>"))
}
