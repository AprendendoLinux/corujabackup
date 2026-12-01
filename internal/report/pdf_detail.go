package report

import (
	"fmt"
	"strings"
	"time"
)

// runDetail desenha o cartão de uma execução: estado, campos, o erro e (se houver) as últimas linhas do log.
func (d *doc) runDetail(r RunRow, loc *time.Location, logLines int) {
	p, b := d.p, d.b
	start := r.StartedAt
	if start == nil {
		start = r.Scheduled
	}
	fields := [][2]string{
		{"Agente", r.Agent}, {"Tipo", r.KindLabel()}, {"Início", fmtTime(start, loc)},
		{"Fim", fmtTime(r.FinishedAt, loc)}, {"Duração", FmtDuration(r.Duration())}, {"Tamanho", FmtBytes(r.BytesOut)},
	}
	if r.Files > 0 {
		fields = append(fields, [2]string{"Itens", fmt.Sprint(r.Files)})
	}
	switch r.CloudStatus {
	case "ok":
		fields = append(fields, [2]string{"Storage", firstNonEmpty(r.Dest, "enviado") + " (conferido por " + r.VerifiedBy + ")"})
	case "failed":
		fields = append(fields, [2]string{"Storage", "o envio para " + firstNonEmpty(r.Dest, "o storage") + " falhou"})
	}
	if r.OutputName != "" {
		fields = append(fields, [2]string{"Arquivo", r.OutputName})
	}
	// medidas: título 8, campos em 3 colunas (9 por linha), erro, log
	rows := (len(fields) + 2) / 3
	d.text(b.Text, "", 8)
	var errLines []string
	if r.Error != "" && r.Status != "ok" {
		errLines = d.wrap(d.tr(r.Error), width-12)
	}
	var logs []string
	if len(r.LogTail) > 0 && logLines > 0 {
		tail := r.LogTail
		if len(tail) > logLines {
			tail = tail[len(tail)-logLines:]
		}
		p.SetFont("Courier", "", 6.6)
		for _, l := range tail {
			logs = append(logs, d.wrap(d.tr(l), width-10)...)
		}
	}
	h := 10 + float64(rows)*9 + 2
	if len(errLines) > 0 {
		h += float64(len(errLines))*3.8 + 6
	}
	if len(logs) > 0 {
		h += float64(len(logs))*2.9 + 9
	}
	if h > bottom-40 { // execução enorme: o log continua na página seguinte
		h = bottom - 40
	}
	d.room(h + 4)
	y := p.GetY() + 2
	d.card(left, y, width, h)
	d.text(b.Text, "B", 9.5)
	d.at(left+4, y+3, width-40, 5, d.fit(r.Job, width-44), "L")
	d.pill(left+width-30, y+3.2, 26, r.Status)
	cy := y + 10
	cw := (width - 8) / 3
	for i, f := range fields {
		x := left + 4 + float64(i%3)*cw
		yy := cy + float64(i/3)*9
		d.text(b.Muted, "", 6.8)
		d.at(x, yy, cw-3, 3.5, f[0], "L")
		d.text(b.Text, "", 8)
		d.at(x, yy+3.6, cw-3, 4.2, d.fit(f[1], cw-4), "L")
	}
	cy += float64(rows)*9 + 1
	if len(errLines) > 0 {
		bh := float64(len(errLines))*3.8 + 3.5
		d.fill(mix(chartStatusColor(r.Status), "#ffffff", 0.88))
		p.RoundedRect(left+4, cy, width-8, bh, 1.5, "1234", "F")
		d.fill(chartStatusColor(r.Status))
		p.Rect(left+4, cy, 1.1, bh, "F")
		d.text(b.Text, "", 8)
		for i, l := range errLines {
			p.SetXY(left+7, cy+1.7+float64(i)*3.8)
			p.CellFormat(width-12, 3.8, l, "", 0, "L", false, 0, "")
		}
		cy += bh + 2.5
	}
	if len(logs) > 0 {
		d.text(b.Muted, "B", 6.8)
		d.at(left+4, cy, width-8, 3.5, "Últimas linhas do log", "L")
		cy += 4.5
		bh := float64(len(logs))*2.9 + 2.5
		if cy+bh > y+h {
			bh = y + h - cy - 2
		}
		d.fill(mix(d.b.Bg, "#ffffff", 0.4))
		p.RoundedRect(left+4, cy, width-8, bh, 1.2, "1234", "F")
		d.text(d.b.Text, "", 6.6)
		p.SetFont("Courier", "", 6.6)
		for i, l := range logs {
			ly := cy + 1.2 + float64(i)*2.9
			if ly+2.9 > cy+bh {
				break
			}
			p.SetXY(left+6, ly)
			p.CellFormat(width-12, 2.9, l, "", 0, "L", false, 0, "")
		}
	}
	p.SetY(y + h + 2)
}

// details lista o cartão de cada execução (o log só nas que falharam ou tiveram avisos).
func (d *doc) details(runs []RunRow, loc *time.Location) {
	if len(runs) == 0 {
		return
	}
	d.p.AddPage()
	d.section("Detalhes das execuções", fmt.Sprintf("%d execução(ões); log nas que precisam de atenção", len(runs)), 30)
	for _, r := range runs {
		n := 0
		if r.Status == "failed" || r.Status == "warning" || r.Status == "missed" {
			n = 18
		}
		d.runDetail(r, loc, n)
	}
}

// PDF é o relatório de uma execução (anexo do aviso por job): o resumo e o log (até as últimas 400 linhas).
func (e RunEvent) PDF() ([]byte, error) {
	b, loc, r := e.Brand, e.loc(), e.Run
	d := newDoc(b, "Relatório da execução", "gerado em "+time.Now().In(loc).Format("02/01/2006 às 15:04"))
	p := d.p
	p.AddPage()
	d.text(b.Text, "B", 17)
	d.at(left, p.GetY(), width, 8, d.fit(r.Job, width), "L")
	p.Ln(8)
	d.text(b.Muted, "", 9)
	d.at(left, p.GetY(), width, 5, "Backup "+strings.ToLower(StatusLabel(r.Status))+" no agente "+r.Agent, "L")
	p.Ln(7)
	full := r
	full.LogTail = nil
	d.runDetail(full, loc, 0)
	if len(r.LogTail) > 0 {
		lines := r.LogTail
		if len(lines) > 400 {
			lines = lines[len(lines)-400:]
		}
		d.section("Log da execução", fmt.Sprintf("%d linha(s)", len(lines)), 20)
		p.SetFont("Courier", "", 6.8)
		d.text(d.b.Text, "", 6.8)
		p.SetFont("Courier", "", 6.8)
		for _, l := range lines {
			for _, w := range d.wrap(d.tr(l), width) {
				if p.GetY()+3.1 > bottom {
					p.AddPage()
					p.SetFont("Courier", "", 6.8)
					d.text(d.b.Text, "", 6.8)
					p.SetFont("Courier", "", 6.8)
				}
				p.SetX(left)
				p.CellFormat(width, 3.1, w, "", 1, "L", false, 0, "")
			}
		}
	}
	return d.bytes()
}
