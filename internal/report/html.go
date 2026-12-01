package report

import (
	"fmt"
	"html"
	"strings"
)

var esc = html.EscapeString

const font = "-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif"

// shell monta o invólucro HTML do e-mail (tabelas + CSS inline, compatível com clientes de e-mail). A logo vai por CID
// ("cid:logo") quando houver.
func shell(b Brand, title, banner, bannerColor, body string, hasLogo bool) string {
	var head string
	if hasLogo {
		head = fmt.Sprintf(`<img src="cid:logo" alt="%s" height="40" style="display:block;height:40px;max-width:200px;border:0">`, esc(b.Name))
	} else {
		head = fmt.Sprintf(`<span style="font-size:22px;font-weight:700;color:#ffffff">%s</span>`, esc(b.Name))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<!doctype html><html lang="pt-BR"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title></head>`, esc(title))
	fmt.Fprintf(&sb, `<body style="margin:0;padding:0;background:%s;font-family:%s;color:%s">`, b.Bg, font, b.Text)
	fmt.Fprintf(&sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:%s"><tr><td align="center" style="padding:24px 12px">`, b.Bg)
	fmt.Fprintf(&sb, `<table role="presentation" width="640" cellpadding="0" cellspacing="0" style="width:100%%;max-width:640px;background:#ffffff;border:1px solid %s;border-radius:12px;overflow:hidden">`, b.Border)
	fmt.Fprintf(&sb, `<tr><td style="background:%s;padding:18px 24px;border-bottom:4px solid %s">%s</td></tr>`, b.Primary, b.Accent, head)
	if banner != "" {
		fmt.Fprintf(&sb, `<tr><td style="padding:20px 24px 4px"><div style="display:inline-block;background:%s;color:#ffffff;border-radius:999px;padding:6px 14px;font-size:14px;font-weight:600">%s</div></td></tr>`, bannerColor, esc(banner))
	}
	fmt.Fprintf(&sb, `<tr><td style="padding:12px 24px 24px;font-size:14px;line-height:1.5">%s</td></tr>`, body)
	fmt.Fprintf(&sb, `<tr><td style="padding:14px 24px;background:%s;border-top:1px solid %s;font-size:12px;color:%s;text-align:center">%s - Versão %s%s</td></tr>`,
		b.Bg, b.Border, b.Muted, esc(b.Name), esc(b.Version), creditHTML(b))
	sb.WriteString(`</table></td></tr></table></body></html>`)
	return sb.String()
}

func badge(b Brand, status string) string {
	return fmt.Sprintf(`<span style="display:inline-block;background:%s;color:#ffffff;border-radius:999px;padding:2px 10px;font-size:12px;font-weight:600;white-space:nowrap">%s</span>`, b.statusColor(status), esc(StatusLabel(status)))
}

func kv(b Brand, k, v string) string {
	return fmt.Sprintf(`<tr><td style="padding:6px 0;color:%s;width:150px;vertical-align:top">%s</td><td style="padding:6px 0;font-weight:500">%s</td></tr>`, b.Muted, esc(k), v)
}

func th(b Brand, s string) string {
	return fmt.Sprintf(`<th align="left" style="padding:8px 10px;font-size:12px;color:%s;border-bottom:2px solid %s;white-space:nowrap">%s</th>`, b.Muted, b.Border, esc(s))
}

func td(b Brand, s string) string {
	return fmt.Sprintf(`<td style="padding:8px 10px;border-bottom:1px solid %s;vertical-align:top">%s</td>`, b.Border, s)
}

func h2(b Brand, s string) string {
	return fmt.Sprintf(`<h2 style="font-size:16px;margin:22px 0 8px;color:%s">%s</h2>`, b.Primary, esc(s))
}

func counter(b Brand, n int, label, color string) string {
	return fmt.Sprintf(`<td align="center" style="padding:10px 6px;border:1px solid %s;border-radius:10px;width:20%%"><div style="font-size:24px;font-weight:700;color:%s">%d</div><div style="font-size:11px;color:%s">%s</div></td><td style="width:6px"></td>`, b.Border, color, n, b.Muted, esc(label))
}

// metric é um indicador do resumo executivo (valor grande e rótulo).
func metric(b Brand, value, label, color string) string {
	return fmt.Sprintf(`<td width="25%%" style="padding:4px"><div style="border:1px solid %s;border-radius:10px;padding:12px 8px;text-align:center">`+
		`<div style="font-size:22px;font-weight:700;color:%s;line-height:1.2">%s</div><div style="font-size:11px;color:%s;margin-top:2px">%s</div></div></td>`,
		b.Border, color, esc(value), b.Muted, esc(label))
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
	fmt.Fprintf(&sb, `<h1 style="font-size:20px;margin:6px 0 2px;color:%s">%s</h1>`, b.Text, esc(d.Title()))
	fmt.Fprintf(&sb, `<p style="margin:0 0 14px;color:%s">Execuções de %s · gerado em %s</p>`, b.Muted, esc(d.Period()), d.Generated.In(loc).Format("02/01/2006 às 15:04"))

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
		fmt.Fprintf(&sb, `<div style="border:1px solid %s;background:%s;border-radius:10px;padding:10px 14px">`, mix(b.Danger, "#ffffff", 0.6), mix(b.Danger, "#ffffff", 0.94))
		for _, a := range d.Attention {
			fmt.Fprintf(&sb, `<div style="margin:4px 0;color:%s">• %s</div>`, b.Danger, esc(a))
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
			fmt.Fprintf(&sb, `<tr><td colspan="6" style="padding:0 10px 10px;border-bottom:1px solid %s"><div style="padding:8px 10px;border-left:3px solid %s;background:#fdf2f2;border-radius:4px;font-size:12px;color:%s">%s</div></td></tr>`,
				b.Border, b.statusColor(r.Status), b.Text, esc(clip(r.Error, 400)))
		}
	}
	sb.WriteString(`</table>`)

	if len(d.Clouds) > 0 {
		sb.WriteString(h2(b, "Nuvens"))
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
				fmt.Fprintf(&sb, `<div style="background:%s;border-radius:6px;height:8px;margin-top:4px"><div style="background:%s;width:%d%%;height:8px;border-radius:6px"></div></div><div style="font-size:12px;color:%s">%s de %s (%d%%)</div>`, b.Border, color, p, b.Muted, FmtBytes(cl.Used), FmtBytes(cl.Total), p)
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
		fmt.Fprintf(&sb, `<p style="margin:20px 0 0;padding:10px 12px;background:%s;border-radius:8px;font-size:13px"><b>Anexos.</b> %s</p>`, b.Bg, esc(n))
	}
	if u := link(b.BaseURL, "/#/historico"); u != "" {
		fmt.Fprintf(&sb, `<p style="margin:16px 0 0"><a href="%s" style="color:%s;font-weight:600">Abrir o histórico completo →</a></p>`, esc(u), b.Primary)
	}
	return shell(b, d.Subject(), d.OverallLabel(), d.overallColor(), sb.String(), len(b.LogoPNG) > 0)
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
	fmt.Fprintf(&sb, `<h1 style="font-size:20px;margin:6px 0 2px;color:%s">%s</h1>`, b.Text, esc(r.Job))
	fmt.Fprintf(&sb, `<p style="margin:0 0 14px;color:%s">Agente %s · %s</p>`, b.Muted, esc(r.Agent), esc(r.KindLabel()))
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr>`)
	start := fmtTime(r.StartedAt, loc)
	if r.StartedAt == nil {
		start = fmtTime(r.Scheduled, loc)
	}
	sb.WriteString(metric(b, StatusLabel(r.Status), "estado", b.statusColor(r.Status)) + metric(b, FmtDuration(r.Duration()), "duração", b.Text) +
		metric(b, FmtBytes(r.BytesOut), "tamanho", b.Text) + metric(b, fmt.Sprint(r.Files), "itens", b.Text))
	sb.WriteString(`</tr></table>`)
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="font-size:14px;margin-top:10px">`)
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
		fmt.Fprintf(&sb, `<div style="margin-top:14px;padding:12px 14px;border-left:4px solid %s;background:#fdf2f2;border-radius:6px;color:%s"><b>O que aconteceu</b><br>%s</div>`, b.statusColor(r.Status), b.Text, esc(r.Error))
	}
	if len(r.LogTail) > 0 && r.Status != "ok" {
		sb.WriteString(h2(b, "Últimas linhas do log"))
		fmt.Fprintf(&sb, `<pre style="margin:0;padding:10px 12px;background:#0f0f11;color:#e4e4e7;border-radius:8px;font-size:11px;line-height:1.45;white-space:pre-wrap;word-break:break-word;font-family:Consolas,Menlo,monospace">%s</pre>`, esc(strings.Join(r.LogTail, "\n")))
	}
	if n := e.attachNote(); n != "" {
		fmt.Fprintf(&sb, `<p style="margin:20px 0 0;padding:10px 12px;background:%s;border-radius:8px;font-size:13px"><b>Anexos.</b> %s</p>`, b.Bg, esc(n))
	}
	if u := link(b.BaseURL, "/#/historico"); u != "" {
		fmt.Fprintf(&sb, `<p style="margin:16px 0 0"><a href="%s" style="color:%s;font-weight:600">Ver o log completo →</a></p>`, esc(u), b.Primary)
	}
	return shell(b, e.Subject(), StatusLabel(r.Status), b.statusColor(r.Status), sb.String(), len(b.LogoPNG) > 0)
}

func (e AgentEvent) HTML() string {
	b, loc := e.Brand, e.Loc
	if loc == nil {
		loc = timeUTC
	}
	body := fmt.Sprintf(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="font-size:14px">%s%s%s</table><p style="color:%s">O agente não dá sinal há mais de %d minutos. Se a máquina dele estiver desligada ou sem rede, os backups agendados não vão rodar.</p>`,
		kv(b, "Agente", "<b>"+esc(e.Agent.Name)+"</b>"), kv(b, "Visto por último", esc(fmtTime(e.Agent.LastSeen, loc))), kv(b, "Versão do agente", esc(e.Agent.Version)), b.Muted, e.Minutes)
	return shell(b, e.Subject(), "Agente offline", b.Danger, body, len(b.LogoPNG) > 0)
}

// creditHTML monta os créditos do rodapé do e-mail (com link, se houver).
func creditHTML(b Brand) string {
	if b.CreditName == "" {
		return ""
	}
	name := esc(b.CreditName)
	if b.CreditURL != "" {
		name = fmt.Sprintf(`<a href="%s" style="color:%s">%s</a>`, esc(b.CreditURL), b.Primary, name)
	}
	return " - " + strings.TrimSpace(esc(b.CreditLabel)+" "+name)
}

// Notice monta um e-mail curto (teste do remetente, código de verificação) com a identidade visual do tema: logo
// ("cid:logo", quando houver), cores e rodapé. body já é HTML.
func Notice(b Brand, title, body string) string {
	inner := fmt.Sprintf(`<h2 style="margin:8px 0 12px;font-size:18px;color:%s">%s</h2>%s`, b.Primary, esc(title), body)
	return shell(b, title, "", "", inner, len(b.LogoPNG) > 0)
}
