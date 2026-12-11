package report

import (
	"fmt"
	"strings"
	"time"
)

// PDF é o resumo em A4, no mesmo visual do e-mail: resultado geral, números, o que precisa de atenção, as garantias, o
// panorama, os backups por dia e, para cada backup, o detalhe completo (todos os bancos, sem o modo compacto).
func (dl Daily) PDF() ([]byte, error) {
	b, loc := dl.Brand, dl.loc()
	d := newDoc(b, "Resumo dos backups", "gerado em "+dl.Generated.In(loc).Format("02/01/2006 às 15:04"))
	p := d.p
	p.AddPage()
	st := dl.overallStatus()
	title := dl.Label
	if title == "" {
		title = "Todos os servidores"
	}
	pdfHero(d, b, st, "RESUMO DOS BACKUPS", title, dl.scopeLine(), dl.SummaryHeadline(), dl.periodLine())

	d.text(b.Text, "", 10)
	for _, l := range d.wrap(d.tr(dl.summaryLead()), width-2) {
		p.SetXY(left+1, p.GetY())
		p.CellFormat(width-2, 5.2, l, "", 1, "L", false, 0, "")
	}
	p.Ln(3)
	var ks []kpi
	for _, t := range dl.summaryTiles() {
		ks = append(ks, kpi{t.label, t.value, t.sub, ""})
	}
	d.kpis(ks)
	d.attention(dl.Attention, dl.overallKind())
	if g := dl.summaryGuarantees(); len(g) > 0 {
		d.section("O que foi garantido", "conferências automáticas em cada backup", 30)
		pdfGuarantees(d, b, g)
	}
	runs := dl.ordered()
	if len(runs) > 0 {
		d.section("Panorama", "um backup por linha, na ordem em que rodaram", 20)
		var rows [][]string
		for _, r := range runs {
			when := "-"
			if t := runTime(r); t != nil {
				when = t.In(loc).Format("02/01 15:04")
			}
			rows = append(rows, []string{r.Job, subjectOf(r), when, FmtDuration(r.Duration()), FmtBytes(r.BytesOut), "@status:" + r.Status})
		}
		d.table([]col{{"Backup", 38, "L"}, {"O que protege", 52, "L"}, {"Início", 24, "L"}, {"Duração", 20, "R"}, {"Tamanho", 20, "R"}, {"Estado", 26, "C"}}, rows)
	}
	if len(dl.History) > 0 {
		first, last := dl.History[0].Day, dl.History[len(dl.History)-1].Day
		d.section(fmt.Sprintf("Últimos %d dias", len(dl.History)), first.Format("02/01")+" a "+last.Format("02/01/2006")+", backups por dia", 50)
		d.historyChart(dl.History)
	}
	full := dl
	full.compact = false
	for _, r := range runs {
		e := full.event(r)
		p.AddPage()
		pdfHero(d, b, r.Status, strings.ToUpper(subjectOf(r)), r.Job, strings.Join(nonEmpty(timeRangeFull(r, loc), FmtDuration(r.Duration()), FmtBytes(r.BytesOut)), " · "), e.Headline(), "")
		if g := e.facts().checks(); len(g) > 0 && (r.Status == "ok" || r.Status == "warning") {
			pdfGuarantees(d, b, g)
		}
		e.pdfProblems(d)
		e.pdfDetails(d)
	}
	return d.bytes()
}

// timeRangeFull é "10/12 21:00 – 11/12 02:58".
func timeRangeFull(r RunRow, loc *time.Location) string {
	t := runTime(r)
	if t == nil {
		return ""
	}
	s := t.In(loc).Format("02/01 15:04")
	if r.FinishedAt != nil && r.StartedAt != nil {
		f := r.FinishedAt.In(loc)
		if f.Format("0102") == r.StartedAt.In(loc).Format("0102") {
			s += " – " + f.Format("15:04")
		} else {
			s += " – " + f.Format("02/01 15:04")
		}
	}
	return s
}
