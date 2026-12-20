package report

// Resumo consolidado no visual do cliente final: um e-mail com todos os servidores (de um cliente ou de todos), com o
// resultado geral, as garantias somadas, o panorama de cada backup e, para cada um, o mesmo detalhe do aviso por job
// (linha do tempo, etapas, bancos, pastas e roteador). Sem log no corpo; os logs vão no .zip anexo.

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// gmailClip é o tamanho de HTML a partir do qual o Gmail corta a mensagem ("Mensagem cortada"); fica uma folga.
const gmailClip = 96_000

// ordered devolve as execuções do período na ordem em que rodaram.
func (d Daily) ordered() []RunRow {
	runs := append([]RunRow(nil), d.Runs...)
	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runTime(runs[i]), runTime(runs[j])
		if a == nil || b == nil {
			return runs[i].ID < runs[j].ID
		}
		return a.Before(*b)
	})
	return runs
}

// event é o aviso de uma execução dentro do resumo (reaproveita as seções do aviso por job).
func (d Daily) event(r RunRow) RunEvent {
	return RunEvent{Brand: d.Brand, Loc: d.loc(), Run: r, inSummary: true, compact: d.compact}
}

// allUnits são as partes (etapas ou execuções simples) de todas as execuções.
func (d Daily) allUnits() []RunRow {
	var out []RunRow
	for _, r := range d.Runs {
		out = append(out, d.event(r).units()...)
	}
	return out
}

// subject é quem a execução protege ("Servidor tokio", "Roteador MikroTik").
func subjectOf(r RunRow) string {
	if r.Kind == "mikrotik" {
		return "Roteador MikroTik · backup feito por " + r.Agent
	}
	s := "Servidor " + r.Agent
	if len(r.Steps) > 0 {
		s += fmt.Sprintf(" · %d etapas", len(r.Steps))
	}
	return s
}

// SummaryHeadline é a frase do resultado geral.
func (d Daily) SummaryHeadline() string {
	if len(d.Runs) == 0 && d.Overall == "ok" {
		return "Nenhum backup rodou neste período"
	}
	switch d.Overall {
	case "fail":
		if d.Counts.Failed+d.Counts.Missed == 0 {
			return "Backups concluídos, mas há um alerta"
		}
		return "Atenção: há backups com problema"
	case "warn":
		return "Backups concluídos, com avisos"
	}
	if d.Counts.Running > 0 {
		return "Backups concluídos até agora"
	}
	return "Todos os backups concluídos com sucesso"
}

func (d Daily) overallStatus() string {
	switch d.Overall {
	case "fail":
		return "failed"
	case "warn":
		return "warning"
	}
	if len(d.Runs) == 0 {
		return "canceled"
	}
	return "ok"
}

// scopeLine conta servidores e roteadores do resumo.
func (d Daily) scopeLine() string {
	servers, routers := map[string]bool{}, map[string]bool{}
	for _, r := range d.Runs {
		if r.Kind == "mikrotik" {
			routers[r.Job] = true
		} else {
			servers[r.Agent] = true
		}
	}
	var p []string
	switch n := len(servers); {
	case n == 1:
		p = append(p, "1 servidor")
	case n > 1:
		p = append(p, fmt.Sprintf("%d servidores", n))
	}
	switch n := len(routers); {
	case n == 1:
		p = append(p, "1 roteador MikroTik")
	case n > 1:
		p = append(p, fmt.Sprintf("%d roteadores MikroTik", n))
	}
	if len(p) == 0 {
		return "Nenhum backup no período"
	}
	return strings.Join(p, " e ")
}

// periodLine descreve o ciclo ("Ciclo de quarta-feira, 10/12 às 07:00 a quinta-feira, 11/12 às 07:00").
func (d Daily) periodLine() string {
	loc := d.loc()
	f, t := d.From.In(loc), d.To.In(loc)
	w := func(x time.Time) string {
		return weekdayPT[x.Weekday()] + ", " + x.Format("02/01") + " às " + x.Format("15:04")
	}
	switch {
	case d.Freq == "weekly":
		return "Semana de " + w(f) + " a " + w(t)
	case d.Freq == "monthly":
		return "Mês de " + w(f) + " a " + w(t)
	case d.Cycle:
		return "Ciclo de " + w(f) + " a " + w(t)
	}
	return "Últimas 24 horas: de " + w(f) + " a " + w(t)
}

func (d Daily) summaryLead() string {
	c := d.Counts
	fin := c.OK + c.Warning + c.Failed + c.Missed
	if fin == 0 && c.Running == 0 {
		return "Nenhum backup rodou neste período."
	}
	var parts []string
	if c.OK > 0 {
		parts = append(parts, plural(c.OK, "concluído com sucesso", "concluídos com sucesso"))
	}
	if c.Warning > 0 {
		parts = append(parts, plural(c.Warning, "com avisos", "com avisos"))
	}
	if c.Failed > 0 {
		parts = append(parts, plural(c.Failed, "com falha", "com falha"))
	}
	if c.Missed > 0 {
		parts = append(parts, plural(c.Missed, "que não rodou", "que não rodaram"))
	}
	if c.Running > 0 {
		parts = append(parts, plural(c.Running, "ainda em andamento", "ainda em andamento"))
	}
	s := fmt.Sprintf("Neste período rodaram %s: %s.", plural(fin+c.Running, "backup", "backups"), joinPT(parts))
	f := factsOf(d.allUnits())
	if f.restoreFull && f.dbTested > 0 && f.dbOK == f.dbTested {
		s += fmt.Sprintf(" Para ter certeza de que dá para recuperar, %s restaurad%s num servidor de teste e conferid%s com a origem.", pluralDB(f.dbOK), oa(f.dbOK), oa(f.dbOK))
	}
	if d.Overall == "ok" && fin > 0 {
		s += " Os detalhes de cada servidor estão abaixo."
	} else if d.Overall != "ok" {
		s += " O que precisa de atenção está logo abaixo."
	}
	return s
}

func joinPT(p []string) string {
	switch len(p) {
	case 0:
		return ""
	case 1:
		return p[0]
	}
	return strings.Join(p[:len(p)-1], ", ") + " e " + p[len(p)-1]
}

func (d Daily) summaryTiles() []tileData {
	c, f := d.Counts, factsOf(d.allUnits())
	fin := c.OK + c.Warning + c.Failed + c.Missed
	var vol int64
	for _, r := range d.Runs {
		if r.Status == "ok" || r.Status == "warning" {
			vol += r.BytesOut
		}
	}
	rate, rateSub := "—", "sem backups terminados"
	if fin > 0 {
		rate = fmt.Sprintf("%d%%", (c.OK+c.Warning)*100/fin)
		rateSub = fmt.Sprintf("%d de %d terminaram bem", c.OK+c.Warning, fin)
	}
	out := []tileData{
		{"Backups", fmtInt(int64(fin + c.Running)), d.scopeLine()},
		{"Volume protegido", FmtBytes(vol), "soma dos backups concluídos"},
	}
	if f.dbTotal > 0 {
		sub := fmt.Sprintf("%d salvos", f.dbSaved)
		if f.dbTested > 0 {
			sub = fmt.Sprintf("%d restaurados no teste", f.dbOK)
		}
		out = append(out, tileData{"Bancos de dados", fmtInt(int64(f.dbTotal)), sub})
	} else {
		out = append(out, tileData{"Duração total", FmtDuration(d.TotalDuration()), "soma das execuções"})
	}
	return append(out, tileData{"Taxa de sucesso", rate, rateSub})
}

func (d Daily) summaryGuarantees() []guarantee {
	c := d.Counts
	fin := c.OK + c.Warning + c.Failed + c.Missed
	var out []guarantee
	if fin > 0 {
		out = append(out, guarantee{c.Failed+c.Missed == 0, fmt.Sprintf("%d de %d backups concluídos", c.OK+c.Warning, fin),
			"Cada servidor tem o seu backup, feito e conferido separadamente, no horário agendado."})
	}
	return append(out, factsOf(d.allUnits()).checks()...)
}

// HTML é o e-mail do resumo.
func (d Daily) HTML() string {
	h := d.html()
	if len(h) > gmailClip && !d.compact {
		c := d
		c.compact = true
		return c.html()
	}
	return h
}

func (d Daily) html() string {
	b, loc := d.Brand, d.loc()
	var sb strings.Builder
	st := d.overallStatus()
	sc := chartStatusColor(st)
	title := d.Label
	if title == "" {
		title = "Todos os servidores"
	}
	fmt.Fprintf(&sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:%s;border:1px solid %s;border-radius:14px"><tr><td style="padding:24px 26px 22px">`, mix(sc, "#ffffff", 0.9), mix(sc, "#ffffff", 0.72))
	fmt.Fprintf(&sb, `<div style="font-size:11px;font-weight:700;letter-spacing:1.4px;text-transform:uppercase;color:%s">Resumo dos backups</div>`, statusInk(st))
	fmt.Fprintf(&sb, `<div style="font-size:28px;font-weight:700;letter-spacing:-0.6px;color:%s;margin-top:6px;line-height:1.15">%s</div>`, b.Text, esc(title))
	fmt.Fprintf(&sb, `<div style="font-size:13.5px;color:%s;margin-top:5px">%s</div>`, b.Muted, esc(d.scopeLine()))
	glyph := map[string]string{"ok": "✓", "warning": "!", "failed": "✕"}[st]
	if glyph == "" {
		glyph = "•"
	}
	fmt.Fprintf(&sb, `<table role="presentation" cellpadding="0" cellspacing="0" style="margin-top:16px"><tr><td style="background:%s;border-radius:999px;padding:7px 16px 7px 8px"><table role="presentation" cellpadding="0" cellspacing="0"><tr>`+
		`<td style="padding-right:9px"><div style="width:22px;height:22px;line-height:22px;border-radius:11px;background:%s;color:%s;text-align:center;font-size:13px;font-weight:700">%s</div></td>`+
		`<td style="font-size:14px;font-weight:700;color:%s">%s</td></tr></table></td></tr></table>`,
		sc, mix(sc, "#ffffff", 0.25), inkOn(sc), glyph, inkOn(sc), esc(d.SummaryHeadline()))
	fmt.Fprintf(&sb, `<div style="font-size:12.5px;color:%s;margin-top:13px">%s</div>`, b.Muted, esc(d.periodLine()))
	sb.WriteString(`</td></tr></table>`)
	fmt.Fprintf(&sb, `<p style="margin:22px 2px 0;font-size:15px;line-height:1.6;color:%s">%s</p>`, b.Text, esc(d.summaryLead()))

	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:20px 0 0"><tr>`)
	for i, t := range d.summaryTiles() {
		sb.WriteString(tile(b, t.label, t.value, t.sub, i))
	}
	sb.WriteString(`</tr></table>`)

	if len(d.Attention) > 0 {
		sb.WriteString(sectionTitle(b, "Precisa de atenção", ""))
		c := chartStatusColor(map[string]string{"fail": "failed", "warn": "warning"}[d.Overall])
		fmt.Fprintf(&sb, `<div style="padding:12px 16px;background:%s;border-radius:12px;border-left:4px solid %s">`, mix(c, "#ffffff", 0.9), c)
		for _, a := range d.Attention {
			fmt.Fprintf(&sb, `<div style="margin:4px 0;font-size:13.5px;line-height:1.5;color:%s">• %s</div>`, b.Text, esc(a))
		}
		sb.WriteString(`</div>`)
	}

	sb.WriteString(guaranteesHTML(b, d.summaryGuarantees(), "Conferências feitas automaticamente em cada backup"))

	runs := d.ordered()
	if d.Aggregated() {
		// semanal e mensal (0.0.85): uma linha por job, e o detalhe só das execuções que não deram certo
		d.perJobHTML(&sb)
		runs = nil
	}
	if len(runs) > 0 {
		sb.WriteString(sectionTitle(b, "Panorama", "Um backup por linha, na ordem em que rodaram"))
		sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:13px">`)
		sb.WriteString("<tr>" + th(b, "Backup") + strings.Replace(th(b, "Horário"), "<th ", `<th class="cb-sm-hide" `, 1) + th(b, "Duração") + th(b, "Tamanho") + th(b, "Estado") + "</tr>")
		for _, r := range runs {
			name := fmt.Sprintf(`<div style="font-weight:700;color:%s">%s</div><div style="font-size:11.5px;color:%s">%s</div>`, b.Text, esc(r.Job), b.Muted, esc(subjectOf(r)))
			when := "—"
			if t := runTime(r); t != nil {
				when = t.In(loc).Format("02/01 15:04")
			}
			sb.WriteString("<tr>" + td(b, name) + strings.Replace(td(b, `<span style="white-space:nowrap">`+esc(when)+`</span>`), "<td ", `<td class="cb-sm-hide" `, 1) +
				td(b, `<span style="white-space:nowrap">`+esc(FmtDuration(r.Duration()))+`</span>`) + td(b, `<span style="white-space:nowrap">`+esc(FmtBytes(r.BytesOut))+`</span>`) + td(b, statusChip(r.Status)) + "</tr>")
		}
		sb.WriteString(`</table>`)
	}

	for _, r := range runs {
		d.runSectionHTML(&sb, r)
	}

	if len(d.History) > 0 {
		sb.WriteString(sectionTitle(b, fmt.Sprintf("Últimos %d dias", len(d.History)), "Backups por dia, pela cor do resultado"))
		sb.WriteString(`<img src="cid:grafico-historico" width="584" alt="Backups por dia" style="display:block;width:100%;max-width:584px;height:auto;border:0">`)
		fmt.Fprintf(&sb, `<p style="margin:6px 2px 0;font-size:12px;color:%s"><span style="color:%s">■</span> sucesso &nbsp; <span style="color:%s">■</span> com avisos &nbsp; <span style="color:%s">■</span> falha &nbsp; <span style="color:%s">■</span> não rodou</p>`,
			b.Muted, stGood, stWarn, stCritical, stSerious)
	}
	if d.compact {
		fmt.Fprintf(&sb, `<p style="margin:18px 2px 0;font-size:12px;color:%s">Para o e-mail não ficar longo demais, os bancos sem ressalva aparecem só pelo nome. A tabela completa, banco a banco, está no PDF anexo.</p>`, b.Muted)
	}
	if n := d.attachNote(); n != "" {
		sb.WriteString(note(b, n))
	}
	if u := link(b.BaseURL, "/#/historico"); u != "" {
		sb.WriteString(button(b, u, "Abrir no painel"))
	}
	return shellKind(b, d.Subject(), "", "", "", sb.String(), len(b.LogoPNG) > 0)
}

// JobTotal é a soma das execuções de um job no período (resumo semanal e mensal).
type JobTotal struct {
	Job, Agent, Kind            string
	OK, Warning, Failed, Missed int
	Bytes                       int64
	Last                        RunRow
}

// Totals soma as execuções do período por job, na ordem do nome.
func (d Daily) Totals() []JobTotal {
	idx := map[string]int{}
	var out []JobTotal
	for _, r := range d.ordered() {
		k := r.Job + "\x00" + r.Agent
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, JobTotal{Job: r.Job, Agent: r.Agent, Kind: r.Kind})
		}
		t := &out[i]
		switch r.Status {
		case "ok":
			t.OK++
		case "warning":
			t.Warning++
		case "failed":
			t.Failed++
		case "missed":
			t.Missed++
		}
		if r.Status == "ok" || r.Status == "warning" {
			t.Bytes += r.BytesOut
		}
		if r.Status != "running" && r.Status != "queued" {
			t.Last = r
		} else if t.Last.Status == "" {
			t.Last = r
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Job) < strings.ToLower(out[j].Job) })
	return out
}

// maxBadDetail é quantas execuções com problema o resumo semanal/mensal detalha no e-mail (as demais vão no PDF).
const maxBadDetail = 12

// perJobHTML é a tabela "Por backup" do resumo semanal e mensal, com o detalhe das execuções que não deram certo.
func (d Daily) perJobHTML(sb *strings.Builder) {
	b, loc := d.Brand, d.loc()
	tots := d.Totals()
	if len(tots) == 0 {
		return
	}
	sb.WriteString(sectionTitle(b, "Por backup", "Quantas vezes cada um rodou no período, quanto salvou e como foi a última"))
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:13px">`)
	sb.WriteString("<tr>" + th(b, "Backup") + th(b, "Sucessos") + th(b, "Problemas") + strings.Replace(th(b, "Salvo"), "<th ", `<th class="cb-sm-hide" `, 1) + th(b, "Última") + "</tr>")
	for _, t := range tots {
		r := RunRow{Kind: t.Kind, Agent: t.Agent}
		name := fmt.Sprintf(`<div style="font-weight:700;color:%s">%s</div><div style="font-size:11.5px;color:%s">%s</div>`, b.Text, esc(t.Job), b.Muted, esc(subjectOf(r)))
		ok := fmt.Sprintf("%d", t.OK+t.Warning)
		if t.Warning > 0 {
			ok += fmt.Sprintf(` <span style="font-size:11.5px;color:%s">(%d com avisos)</span>`, b.Muted, t.Warning)
		}
		bad := "0"
		if n := t.Failed + t.Missed; n > 0 {
			bad = fmt.Sprintf(`<b style="color:%s">%d</b>`, statusInk("failed"), n)
		}
		last := statusChip(t.Last.Status)
		if at := runTime(t.Last); at != nil {
			last = fmt.Sprintf(`<div>%s</div><div style="font-size:11.5px;color:%s;margin-top:3px;white-space:nowrap">%s</div>`, last, b.Muted, at.In(loc).Format("02/01 15:04"))
		}
		sb.WriteString("<tr>" + td(b, name) + td(b, ok) + td(b, bad) + strings.Replace(td(b, `<span style="white-space:nowrap">`+esc(FmtBytes(t.Bytes))+`</span>`), "<td ", `<td class="cb-sm-hide" `, 1) + td(b, last) + "</tr>")
	}
	sb.WriteString(`</table>`)
	var badRuns []RunRow
	for _, r := range d.ordered() {
		if r.Status == "failed" || r.Status == "missed" || r.Status == "warning" {
			badRuns = append(badRuns, r)
		}
	}
	if len(badRuns) == 0 {
		return
	}
	sb.WriteString(sectionTitle(b, "O que não deu certo", "Cada execução com falha ou com avisos, com o motivo"))
	extra := 0
	if len(badRuns) > maxBadDetail {
		extra = len(badRuns) - maxBadDetail
		badRuns = badRuns[len(badRuns)-maxBadDetail:] // as mais recentes
	}
	for _, r := range badRuns {
		d.runSectionHTML(sb, r)
	}
	if extra > 0 {
		fmt.Fprintf(sb, `<p style="margin:14px 2px 0;font-size:12px;color:%s">E mais %d execuç%s com problema, mais antigas: estão no PDF anexo e no Histórico do painel.</p>`, b.Muted, extra, map[bool]string{true: "ão", false: "ões"}[extra == 1])
	}
}

// runSectionHTML é a parte de um backup no resumo: o cabeçalho com o resultado, as conferências e o detalhe.
func (d Daily) runSectionHTML(sb *strings.Builder, r RunRow) {
	b, loc := d.Brand, d.loc()
	e := d.event(r)
	sc := chartStatusColor(r.Status)
	var line []string
	if t := runTime(r); t != nil {
		line = append(line, t.In(loc).Format("02/01 às 15:04"))
	}
	if du := r.Duration(); du > 0 {
		line = append(line, FmtDuration(du))
	}
	if r.BytesOut > 0 {
		line = append(line, FmtBytes(r.BytesOut))
	}
	fmt.Fprintf(sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="margin:44px 0 0;background:%s;border-radius:12px;border-left:5px solid %s"><tr><td style="padding:16px 18px">`, mix(sc, "#ffffff", 0.92), sc)
	fmt.Fprintf(sb, `<div style="font-size:11px;font-weight:700;letter-spacing:0.8px;text-transform:uppercase;color:%s">%s</div>`, statusInk(r.Status), esc(subjectOf(r)))
	fmt.Fprintf(sb, `<div style="font-size:21px;font-weight:700;letter-spacing:-0.4px;color:%s;margin-top:4px">%s</div>`, b.Text, esc(r.Job))
	fmt.Fprintf(sb, `<div style="font-size:12.5px;color:%s;margin-top:3px">%s</div>`, b.Muted, esc(strings.Join(line, " · ")))
	if g := e.facts().checks(); len(g) > 0 && (r.Status == "ok" || r.Status == "warning") {
		sb.WriteString(`<div style="margin-top:10px;line-height:2">`)
		for _, it := range g {
			fg, bg, m := statusInk("ok"), "#ffffff", "✓"
			if !it.ok {
				fg, m = statusInk("failed"), "✕"
			}
			fmt.Fprintf(sb, `<span style="display:inline-block;background:%s;color:%s;border-radius:999px;padding:1px 9px;margin:0 4px 0 0;font-size:11.5px;font-weight:600;white-space:nowrap">%s %s</span>`, bg, fg, m, esc(it.title))
		}
		sb.WriteString(`</div>`)
	}
	fmt.Fprintf(sb, `</td><td align="right" valign="top" style="padding:16px 18px 0 0">%s</td></tr></table>`, statusChip(r.Status))
	e.problemsHTML(sb)
	e.detailsHTML(sb)
}

// Images são os gráficos do e-mail do resumo: a linha do tempo de cada job com etapas e os backups por dia.
func (d Daily) Images() []Image {
	var out []Image
	for _, r := range d.Runs {
		if len(r.Steps) > 0 {
			e := d.event(r)
			out = append(out, Image{CID: e.timelineCID(), MIME: "image/png", Data: e.TimelinePNG(584)})
		}
	}
	if len(d.History) > 0 {
		out = append(out, Image{CID: "grafico-historico", MIME: "image/png", Data: HistoryPNG(d.History, d.Brand, 584, 170)})
	}
	return out
}
