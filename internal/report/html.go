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
	fmt.Fprintf(&sb, `<!doctype html><html lang="pt-BR"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light"><title>%s</title>`+
		`%s</head>`, esc(title), emailCSS(b))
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
	fmt.Fprintf(&sb, `<tr><td class="cb-pad" style="padding:20px 28px 28px;font-size:14px;line-height:1.55">%s</td></tr>`, body)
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

func (e AgentEvent) HTML() string {
	b, loc := e.Brand, e.Loc
	if loc == nil {
		loc = timeUTC
	}
	if e.Back {
		rows := kv(b, "Agente", "<b>"+esc(e.Agent.Name)+"</b>") + kv(b, "Sem sinal desde", esc(fmtTime(e.Since, loc))) + kv(b, "Voltou em", esc(fmtTime(e.Agent.LastSeen, loc)))
		if d := e.Downtime(); d != "" {
			rows += kv(b, "Tempo fora", esc(d))
		}
		body := fmt.Sprintf(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="font-size:14px">%s</table><p style="color:%s">O agente voltou a dar sinal. Os backups agendados voltam a rodar normalmente; os que estavam marcados para o tempo em que ele ficou fora aparecem como perdidos no histórico.</p>`, rows, b.Muted)
		return shellKind(b, e.Subject(), "Agente voltou", b.Ok, "ok", body, len(b.LogoPNG) > 0)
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
