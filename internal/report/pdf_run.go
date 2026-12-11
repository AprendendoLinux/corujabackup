package report

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// PDF é o relatório de uma execução (anexo do aviso por job), para o cliente final: o mesmo conteúdo do e-mail, sem
// log (o log vai num anexo próprio).
func (e RunEvent) PDF() ([]byte, error) {
	b, loc, r := e.Brand, e.loc(), e.Run
	d := newDoc(b, "Relatório de backup", "gerado em "+time.Now().In(loc).Format("02/01/2006 às 15:04"))
	p := d.p
	p.AddPage()

	sub := "Servidor " + r.Agent
	if r.Kind == "mikrotik" {
		sub = "Roteador MikroTik · backup feito por " + r.Agent
	}
	if len(r.Steps) > 0 {
		sub += fmt.Sprintf(" · %d etapas", len(r.Steps))
	}
	pdfHero(d, b, r.Status, "RELATÓRIO DE BACKUP", r.Job, sub, e.Headline(), capitalize(e.When()))

	// abertura
	if lead := e.Lead(); lead != "" {
		d.text(b.Text, "", 10)
		for _, l := range d.wrap(d.tr(lead), width-2) {
			p.SetXY(left+1, p.GetY())
			p.CellFormat(width-2, 5.2, l, "", 1, "L", false, 0, "")
		}
		p.Ln(3)
	}

	// números
	var ks []kpi
	for _, t := range e.tiles() {
		ks = append(ks, kpi{t.label, t.value, t.sub, ""})
	}
	d.kpis(ks)

	e.pdfProblems(d)
	if g := e.guarantees(); len(g) > 0 {
		d.section("O que foi garantido", "conferências automáticas em cada backup", 30)
		pdfGuarantees(d, b, g)
	}
	e.pdfDetails(d)
	if len(e.History) >= 2 {
		d.section("Últimas execuções", fmt.Sprintf("tamanho do backup nas últimas %d execuções deste job", len(e.History)), 56)
		e.pdfHistory(d)
	}
	if n := e.attachNote(); n != "" && e.AttachLog {
		d.room(14)
		p.Ln(4)
		d.text(b.Muted, "", 8)
		for _, l := range d.wrap(d.tr("O log técnico completo desta execução vai junto, num arquivo .log separado."), width) {
			p.SetX(left)
			p.CellFormat(width, 4.2, l, "", 1, "L", false, 0, "")
		}
	}
	return d.bytes()
}

func (e RunEvent) pdfProblems(d *doc) {
	b, p := e.Brand, d.p
	type prob struct{ where, err, hint, status string }
	var ps []prob
	if e.Run.Error != "" && e.Run.Status != "ok" {
		ps = append(ps, prob{"", e.Run.Error, e.Run.Hint, e.Run.Status})
	}
	for _, s := range e.Run.Steps {
		if s.Error != "" && s.Status != "ok" && s.Error != e.Run.Error {
			ps = append(ps, prob{e.StepName(s), s.Error, s.Hint, s.Status})
		}
	}
	if len(ps) == 0 {
		return
	}
	d.section("O que aconteceu", "", 24)
	for _, x := range ps {
		d.text(b.Text, "", 8.6)
		lines := d.wrap(d.tr(clip(x.err, 700)), width-14)
		var hint []string
		if x.hint != "" {
			hint = d.wrap(d.tr("O que fazer: "+strings.ReplaceAll(x.hint, "\n", " ")), width-14)
		}
		h := float64(len(lines)+len(hint))*4.3 + 7
		if x.where != "" {
			h += 5
		}
		if len(hint) > 0 {
			h += 2
		}
		d.room(h + 3)
		y := p.GetY()
		c := chartStatusColor(x.status)
		d.fill(mix(c, "#ffffff", 0.9))
		p.RoundedRect(left, y, width, h, 2.5, "1234", "F")
		d.fill(c)
		p.Rect(left, y, 1.4, h, "F")
		cy := y + 3.5
		if x.where != "" {
			d.text(statusInk(x.status), "X", 7.5)
			d.at(left+6, cy, width-12, 4, strings.ToUpper(x.where), "L")
			cy += 5
		}
		d.text(b.Text, "", 8.6)
		for _, l := range lines {
			p.SetXY(left+6, cy)
			p.CellFormat(width-12, 4.3, l, "", 0, "L", false, 0, "")
			cy += 4.3
		}
		if len(hint) > 0 {
			cy += 2
			d.text(b.Text, "B", 8.6)
			for _, l := range hint {
				p.SetXY(left+6, cy)
				p.CellFormat(width-12, 4.3, l, "", 0, "L", false, 0, "")
				cy += 4.3
			}
		}
		p.SetY(y + h + 3)
	}
}

func pdfGuarantees(d *doc, b Brand, g []guarantee) {
	p := d.p
	type item struct {
		g     guarantee
		lines []string
	}
	var items []item
	total := 4.0
	for _, it := range g {
		d.text(b.Muted, "", 8.2)
		l := d.wrap(d.tr(it.text), width-22)
		items = append(items, item{it, l})
		total += 5.5 + float64(len(l))*3.9 + 3.5
	}
	d.room(math.Min(total, 120))
	y := p.GetY()
	d.fill(mix(b.Bg, "#ffffff", 0.5))
	p.RoundedRect(left, y, width, total, 3, "1234", "F")
	cy := y + 4
	for _, it := range items {
		h := 5.5 + float64(len(it.lines))*3.9
		c, kind := stGood, "ok"
		if !it.g.ok {
			c, kind = stCritical, "fail"
		}
		d.icon(left+8, cy+2.6, 2.7, kind, c)
		d.text(b.Text, "X", 9.6)
		d.at(left+14, cy, width-20, 5, it.g.title, "L")
		d.text(b.Muted, "", 8.2)
		for i, l := range it.lines {
			p.SetXY(left+14, cy+5.3+float64(i)*3.9)
			p.CellFormat(width-20, 3.9, l, "", 0, "L", false, 0, "")
		}
		cy += h + 3.5
	}
	p.SetY(y + total + 2)
}

func (e RunEvent) pdfTimeline(d *doc) {
	b, p, loc := e.Brand, d.p, e.loc()
	steps := e.Run.Steps
	var t0, t1 time.Time
	for _, s := range steps {
		if s.StartedAt != nil && (t0.IsZero() || s.StartedAt.Before(t0)) {
			t0 = *s.StartedAt
		}
		if s.FinishedAt != nil && s.FinishedAt.After(t1) {
			t1 = *s.FinishedAt
		}
	}
	if t0.IsZero() || !t1.After(t0) {
		return
	}
	step := tickStep(t1.Sub(t0))
	a := t0.In(loc).Truncate(step)
	if a.After(t0) {
		a = a.Add(-step)
	}
	z := t1.In(loc).Truncate(step)
	if z.Before(t1) {
		z = z.Add(step)
	}
	rowH := 8.0
	y := p.GetY() + 1
	x0, x1 := left+42, left+width-22
	xOf := func(t time.Time) float64 { return x0 + (x1-x0)*t.Sub(a).Seconds()/z.Sub(a).Seconds() }
	bottomY := y + rowH*float64(len(steps))
	p.SetLineWidth(0.15)
	for t := a; !t.After(z); t = t.Add(step) {
		x := xOf(t)
		d.draw(mix(b.Border, "#ffffff", 0.3))
		p.Line(x, y, x, bottomY)
		d.text(b.Muted, "", 6.8)
		d.at(x-8, bottomY+1.2, 16, 4, t.In(loc).Format("15:04"), "C")
	}
	d.draw(mix(b.Muted, "#ffffff", 0.55))
	p.Line(x0, bottomY, x1, bottomY)
	for i, s := range steps {
		cy := y + rowH*float64(i) + rowH/2
		d.text(b.Text, "B", 8.2)
		d.at(left, cy-2.2, 40, 4.4, d.fit(e.StepName(s), 39), "L")
		if s.StartedAt == nil {
			continue
		}
		end := t1
		if s.FinishedAt != nil {
			end = *s.FinishedAt
		}
		bx0, bx1 := xOf(*s.StartedAt), xOf(end)
		if bx1-bx0 < 1.2 {
			bx1 = bx0 + 1.2
		}
		c := chartStatusColor(s.Status)
		d.fill(c)
		p.RoundedRect(bx0, cy-2.2, bx1-bx0, 4.4, math.Min(1.2, (bx1-bx0)/2), "1234", "F")
		lbl := FmtDuration(s.Duration())
		d.text(b.Muted, "", 7)
		lw := p.GetStringWidth(lbl)
		switch {
		case bx1+2+lw < left+width:
			d.at(bx1+1.5, cy-2, lw+1, 4, lbl, "L")
		case bx1-bx0 > lw+4:
			d.text(inkOn(c), "", 7)
			d.at(bx1-lw-2.5, cy-2, lw+1, 4, lbl, "L")
		default:
			d.at(bx0-lw-2.5, cy-2, lw+1, 4, lbl, "L")
		}
	}
	p.SetY(bottomY + 8)
}

func (e RunEvent) pdfDBs(d *doc, u RunRow, dd RunDetail) {
	saved, total, tested, ok := dd.DBCounts()
	title := "Bancos de dados"
	if len(e.Run.Steps) > 0 {
		title += " · " + e.StepName(u)
	}
	sub := []string{}
	if el := dd.EngineLabel(); el != "" {
		sub = append(sub, el)
	}
	sub = append(sub, fmt.Sprintf("%d de %d salvos", saved, total))
	if tested > 0 {
		sub = append(sub, fmt.Sprintf("%d restaurados no teste", ok))
	}
	d.section(title, strings.Join(sub, " · "), 24)
	full := dd.RestoreMode == "full"
	var rows [][]string
	for _, x := range dd.DBs {
		bk := "@dot:" + stGood + "|salvo"
		switch {
		case !x.Saved:
			bk = "@dot:" + stCritical + "|não salvo"
		case x.Warn != "":
			bk = "@dot:" + stWarn + "|com aviso"
		}
		size := FmtBytes(x.Bytes)
		if !x.Saved {
			size = "—"
		}
		row := []string{x.Name, size, tablesOf(x), bk}
		if full {
			rs := "—"
			switch x.Restore {
			case "ok":
				rs = "@dot:" + stGood + "|conferido"
			case "retry":
				rs = "@dot:" + stGood + "|conferido*"
			case "failed":
				rs = "@dot:" + stCritical + "|falhou"
			}
			row = append(row, rs)
		}
		rows = append(rows, row)
	}
	cols := []col{{"Banco", 74, "L"}, {"Tamanho", 26, "R"}, {"Tabelas", 20, "R"}, {"Backup", 28, "L"}}
	if full {
		cols = append(cols, col{"Restauração", 32, "L"})
	} else {
		cols[0].w += 32
	}
	d.table(cols, rows)
	var notes []string
	for _, x := range dd.DBs {
		if n := firstNonEmpty(x.Err, x.Warn, failedNote(x)); n != "" {
			notes = append(notes, x.Name+": "+clip(n, 300))
		}
	}
	for _, x := range dd.DBs {
		if x.Restore == "retry" {
			notes = append(notes, "* restaurado depois dos outros: usa tabelas de outro banco e precisa que ele exista antes.")
			break
		}
	}
	if len(notes) > 0 {
		d.p.Ln(1.5)
		d.text(e.Muted, "", 7.4)
		for _, n := range notes {
			for _, l := range d.wrap(d.tr(n), width-2) {
				d.room(4)
				d.p.SetX(left + 1)
				d.p.CellFormat(width-2, 3.6, l, "", 1, "L", false, 0, "")
			}
		}
	}
}

func (e RunEvent) pdfFiles(d *doc, u RunRow, dd RunDetail) {
	b, p := e.Brand, d.p
	title := "Arquivos e pastas protegidos"
	if len(e.Run.Steps) > 0 {
		title += " · " + e.StepName(u)
	}
	parts := []string{fmtInt(u.Files) + " itens", FmtBytes(u.BytesOut)}
	if red := reduction(u.BytesSource, u.BytesOut); red != "" {
		parts = append(parts, red+" compactado")
	}
	d.section(title, strings.Join(parts, " · "), 14)
	x, y := left, p.GetY()
	for _, path := range dd.Paths {
		d.mono(b.Text, 7.6)
		w := p.GetStringWidth(d.tr(path)) + 6
		if x+w > left+width {
			x, y = left, y+7.5
		}
		d.room(8)
		d.fill(mix(b.Bg, "#ffffff", 0.4))
		d.draw(b.Border)
		p.SetLineWidth(0.2)
		p.RoundedRect(x, y, w, 5.8, 1.6, "1234", "FD")
		d.mono(b.Text, 7.6)
		d.at(x+3, y+0.6, w-6, 4.6, path, "L")
		x += w + 2.5
	}
	p.SetY(y + 8)
	if dd.Incremental != "" {
		d.text(b.Muted, "", 8)
		for _, l := range d.wrap(d.tr("Backup incremental: "+dd.Incremental+"."), width) {
			p.SetX(left)
			p.CellFormat(width, 4.2, l, "", 1, "L", false, 0, "")
		}
	}
}

func (e RunEvent) pdfRouter(d *doc, dd RunDetail) {
	d.section("Roteador MikroTik", strings.Join(nonEmpty(dd.RouterName, strings.TrimSpace("RouterOS "+dd.RouterOS), dd.RouterBoard), " · "), 20)
	var rows [][]string
	for _, f := range dd.RouterFiles {
		what := f.What
		if f.Sensitive {
			what += " (guarde com cuidado)"
		}
		rows = append(rows, []string{what, f.Name, f.Size})
	}
	d.table([]col{{"Conteúdo", 78, "L"}, {"Arquivo", 76, "L"}, {"Tamanho", 26, "R"}}, rows)
	d.p.Ln(1.5)
	d.text(e.Muted, "", 7.6)
	for _, l := range d.wrap(d.tr("Com estes arquivos dá para reconstruir o roteador: o export recria a configuração em qualquer equipamento, e o backup binário restaura o mesmo modelo por completo."), width-2) {
		d.p.SetX(left + 1)
		d.p.CellFormat(width-2, 3.8, l, "", 1, "L", false, 0, "")
	}
}

func (e RunEvent) pdfHistory(d *doc) {
	b, p, loc := e.Brand, d.p, e.loc()
	runs := e.History
	const plotH = 36.0
	d.room(plotH + 18)
	y := p.GetY() + 2
	var maxB int64
	for _, r := range runs {
		if r.BytesOut > maxB {
			maxB = r.BytesOut
		}
	}
	unit, uname := unitFor(maxB)
	top, step := niceMax(float64(maxB)/unit, 4)
	if top <= 0 {
		top, step = 1, 1
	}
	x0 := left + 16
	pw := width - 16
	base := y + plotH
	p.SetLineWidth(0.15)
	for v := 0.0; v <= top+1e-9; v += step {
		yy := base - v/top*plotH
		d.draw(mix(b.Border, "#ffffff", 0.2))
		if v == 0 {
			d.draw(mix(b.Muted, "#ffffff", 0.45))
		}
		p.Line(x0, yy, x0+pw, yy)
		d.text(b.Muted, "", 6.6)
		d.at(left, yy-2, 14.5, 4, trimNum(v)+" "+uname, "R")
	}
	band := pw / float64(len(runs))
	bw := math.Min(10, band*0.6)
	maxI := 0
	for i, r := range runs {
		if r.BytesOut > runs[maxI].BytesOut {
			maxI = i
		}
	}
	for i, r := range runs {
		cx := x0 + band*float64(i) + band/2
		h := float64(r.BytesOut) / unit / top * plotH
		if h < 0.6 {
			h = 0.6
		}
		d.fill(chartStatusColor(r.Status))
		p.RoundedRect(cx-bw/2, base-h, bw, h, math.Min(1, h/2), "12", "F")
		if i == maxI || i == len(runs)-1 {
			d.text(b.Text, "B", 6.8)
			d.at(cx-12, base-h-4.4, 24, 4, FmtBytes(r.BytesOut), "C")
		}
		if r.StartedAt != nil && (len(runs) <= 10 || i%2 == (len(runs)-1)%2) {
			d.text(b.Muted, "", 6.5)
			d.at(cx-band/2, base+1.2, band, 4, r.StartedAt.In(loc).Format("02/01"), "C")
		}
	}
	seen := map[string]bool{}
	for _, r := range runs {
		seen[r.Status] = true
	}
	var leg [][2]string
	for _, s := range []string{"ok", "warning", "failed", "missed", "canceled"} {
		if seen[s] {
			leg = append(leg, [2]string{StatusLabel(s), chartStatusColor(s)})
		}
	}
	d.legend(left, base+6.5, leg)
	p.SetY(base + 13)
}

// pdfDetails são as seções do detalhe: linha do tempo e etapas, bancos, arquivos e MikroTik.
func (e RunEvent) pdfDetails(d *doc) {
	r, loc := e.Run, e.loc()
	f := e.facts()
	if len(r.Steps) > 0 {
		d.section("Linha do tempo", "quando cada etapa rodou e quanto tempo levou", float64(len(r.Steps))*8+14)
		e.pdfTimeline(d)
		d.section("Etapas", "", 20)
		var rows [][]string
		for _, s := range r.Steps {
			rows = append(rows, []string{e.StepName(s), kindName(s), timeRange(s, loc), FmtDuration(s.Duration()), FmtBytes(s.BytesOut), "@status:" + s.Status})
		}
		d.table([]col{{"Etapa", 46, "L"}, {"Tipo", 36, "L"}, {"Horário", 26, "L"}, {"Duração", 22, "R"}, {"Tamanho", 24, "R"}, {"Estado", 26, "C"}}, rows)
	}

	for _, u := range f.units {
		if dd := detailOf(u); dd.HasDBs() {
			e.pdfDBs(d, u, dd)
		}
	}
	for _, u := range f.units {
		if dd := detailOf(u); len(dd.Paths) > 0 {
			e.pdfFiles(d, u, dd)
		}
	}
	for _, u := range f.units {
		if dd := detailOf(u); dd.RouterName != "" || len(dd.RouterFiles) > 0 {
			e.pdfRouter(d, dd)
		}
	}
}

// pdfHero é a faixa do resultado (clara, na cor do estado): rótulo, título, subtítulo, selo e quando.
func pdfHero(d *doc, b Brand, status, eyebrow, title, sub, headline, when string) {
	p := d.p
	d.room(50)
	y := p.GetY() - 2
	sc := chartStatusColor(status)
	hh := 45.0
	if when == "" {
		hh = 39
	}
	d.fill(mix(sc, "#ffffff", 0.9))
	d.draw(mix(sc, "#ffffff", 0.72))
	p.SetLineWidth(0.25)
	p.RoundedRect(left, y, width, hh, 4, "1234", "FD")
	d.text(statusInk(status), "X", 7.2)
	d.at(left+8, y+5.5, width-16, 4, d.fit(eyebrow, width-16), "L")
	d.text(b.Text, "X", 20)
	d.at(left+8, y+10.5, width-16, 9, d.fit(title, width-16), "L")
	d.text(b.Muted, "", 9)
	d.at(left+8, y+19.5, width-16, 5, d.fit(sub, width-16), "L")
	d.text(inkOn(sc), "X", 9.5)
	pw := p.GetStringWidth(d.tr(headline)) + 15
	d.fill(sc)
	p.RoundedRect(left+8, y+27, pw, 8, 4, "1234", "F")
	kind := map[string]string{"ok": "ok", "warning": "warn"}[status]
	if status == "canceled" || status == "running" || status == "queued" {
		d.fill(mix(sc, "#ffffff", 0.25))
		p.Circle(left+12.6, y+31, 2.7, "F")
	} else {
		d.icon(left+12.6, y+31, 2.7, kind, mix(sc, "#ffffff", 0.25))
	}
	d.text(inkOn(sc), "X", 9.5)
	d.at(left+17, y+27, pw-10, 8, headline, "L")
	if when != "" {
		d.text(b.Muted, "", 8)
		d.at(left+8, y+38, width-16, 4, when, "L")
	}
	p.SetY(y + hh + 5)
}
