package report

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/go-pdf/fpdf"
)

// Cores fixas dos estados nos gráficos e selos do PDF (paleta de estados validada para daltonismo; não muda com o tema,
// e sempre aparece junto de um rótulo). A ordem de empilhamento sucesso › aviso › falha › perdido mantém vizinhas que
// se distinguem.
var (
	stGood     = "#0aac23"
	stWarn     = "#fbb315"
	stCritical = "#dc3c3d"
	stSerious  = "#f18a59"
	seriesBlue = "#257de0" // série única (volume)
	inkDark    = "#0b0b0b" // texto sobre o amarelo
)

func chartStatusColor(s string) string {
	switch s {
	case "ok":
		return stGood
	case "warning":
		return stWarn
	case "failed":
		return stCritical
	case "missed":
		return stSerious
	}
	return "#9c9c9c"
}

// inkOn devolve a cor do texto escrito dentro de um preenchimento de estado.
func inkOn(fill string) string {
	if fill == stWarn {
		return inkDark
	}
	return "#ffffff"
}

func rgb(hex string) (int, int, int) {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return 0, 0, 0
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, 0, 0
	}
	return int(v >> 16 & 255), int(v >> 8 & 255), int(v & 255)
}

// mix mistura a com b (t=0 → a; t=1 → b).
func mix(a, b string, t float64) string {
	ar, ag, ab := rgb(a)
	br, bg, bb := rgb(b)
	f := func(x, y int) int { return int(math.Round(float64(x) + (float64(y)-float64(x))*t)) }
	return fmt.Sprintf("#%02x%02x%02x", f(ar, br), f(ag, bg), f(ab, bb))
}

const (
	left   = 15.0
	width  = 180.0
	bottom = 277.0
)

type doc struct {
	p     *fpdf.Fpdf
	b     Brand
	tr    func(string) string
	title string
	sub   string
	logo  bool
}

func newDoc(b Brand, title, sub string) *doc {
	p := fpdf.New("P", "mm", "A4", "")
	d := &doc{p: p, b: b, tr: func(s string) string { return s }, title: title, sub: sub}
	p.AddUTF8FontFromBytes("Inter", "", interRegular)
	p.AddUTF8FontFromBytes("Inter", "B", interBold)
	p.AddUTF8FontFromBytes("InterSB", "", interSemiBold)
	p.AddUTF8FontFromBytes("Mono", "", monoTTF)
	p.SetTitle(title, true)
	p.SetAuthor(b.Name, true)
	p.SetCreator(b.Name, true)
	p.SetMargins(left, 30, left)
	p.SetAutoPageBreak(true, 20)
	p.AliasNbPages("{nb}")
	if len(b.LogoPNG) > 0 {
		t := "PNG"
		switch b.LogoMIME {
		case "image/jpeg":
			t = "JPG"
		case "image/gif":
			t = "GIF"
		}
		p.RegisterImageOptionsReader("logo", fpdf.ImageOptions{ImageType: t, ReadDpi: false}, bytes.NewReader(b.LogoPNG))
		d.logo = p.Ok()
		if !d.logo {
			p.ClearError()
		}
	}
	p.SetHeaderFunc(d.header)
	p.SetFooterFunc(d.footer)
	return d
}

func (d *doc) fill(c string) { r, g, b := rgb(c); d.p.SetFillColor(r, g, b) }
func (d *doc) draw(c string) { r, g, b := rgb(c); d.p.SetDrawColor(r, g, b) }

// text escolhe cor e fonte: "" (Inter), "B" (Inter SemiBold, o destaque padrão) ou "X" (Inter Bold, títulos).
func (d *doc) text(color string, style string, size float64) {
	r, g, b := rgb(color)
	d.p.SetTextColor(r, g, b)
	switch style {
	case "B":
		d.p.SetFont("InterSB", "", size)
	case "X":
		d.p.SetFont("Inter", "B", size)
	default:
		d.p.SetFont("Inter", "", size)
	}
}

// mono é a fonte do log.
func (d *doc) mono(color string, size float64) {
	r, g, b := rgb(color)
	d.p.SetTextColor(r, g, b)
	d.p.SetFont("Mono", "", size)
}

// at escreve s em (x, y) numa caixa de largura w.
func (d *doc) at(x, y, w, h float64, s, align string) {
	d.p.SetXY(x, y)
	d.p.CellFormat(w, h, d.tr(s), "", 0, align, false, 0, "")
}

// fit corta o texto com "..." até caber em w mm (na fonte atual).
func (d *doc) fit(s string, w float64) string {
	t := d.tr(s)
	if d.p.GetStringWidth(t) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 && d.p.GetStringWidth(d.tr(string(r)+"...")) > w {
		r = r[:len(r)-1]
	}
	return string(r) + "..."
}

func (d *doc) header() {
	p := d.p
	d.fill(d.b.Primary)
	p.Rect(0, 0, 210, 1.8, "F")
	x := left
	if d.logo {
		if info := p.GetImageInfo("logo"); info != nil && info.Height() > 0 {
			w := 9 * info.Width() / info.Height()
			p.ImageOptions("logo", left, 6.5, w, 9, false, fpdf.ImageOptions{}, 0, "")
			if p.Error() != nil {
				p.ClearError()
			} else {
				x += w + 3
			}
		}
	}
	d.text(d.b.Text, "X", 12)
	d.at(x, 8, 90, 6, d.b.Name, "L")
	d.text(d.b.Text, "B", 9.5)
	d.at(95, 7, 100, 5, d.title, "R")
	d.text(d.b.Muted, "", 7.5)
	d.at(95, 12, 100, 4, d.sub, "R")
	d.draw(d.b.Border)
	p.SetLineWidth(0.25)
	p.Line(left, 20.5, left+width, 20.5)
	p.SetY(30)
}

func (d *doc) footer() {
	p := d.p
	d.draw(d.b.Border)
	p.SetLineWidth(0.2)
	p.Line(left, 283, left+width, 283)
	d.text(d.b.Muted, "", 7)
	d.at(left, 284.5, 140, 4, fmt.Sprintf("%s - Versão %s%s", d.b.Name, d.b.Version, d.b.Credit()), "L")
	d.at(left+140, 284.5, 40, 4, fmt.Sprintf("Página %d de {nb}", p.PageNo()), "R")
}

// room garante h mm livres na página (senão começa outra).
func (d *doc) room(h float64) {
	if d.p.GetY()+h > bottom {
		d.p.AddPage()
	}
}

// section abre uma seção: título com um traço da cor primária à esquerda e um subtítulo opcional.
func (d *doc) section(title, sub string, need float64) {
	d.room(need + 12)
	p := d.p
	p.Ln(4)
	y := p.GetY()
	d.fill(d.b.Primary)
	p.RoundedRect(left, y+1.6, 2.6, 2.6, 0.8, "1234", "F")
	d.text(d.b.Text, "X", 11.5)
	d.at(left+4.6, y, 120, 6.2, title, "L")
	if sub != "" {
		d.text(d.b.Muted, "", 7.3)
		d.at(left+60, y+0.6, width-60, 5.4, sub, "R")
	}
	d.draw(d.b.Border)
	p.SetLineWidth(0.2)
	p.Line(left, y+7.6, left+width, y+7.6)
	p.SetY(y + 10.5)
}

func (d *doc) card(x, y, w, h float64) {
	d.draw(d.b.Border)
	d.p.SetLineWidth(0.22)
	d.fill("#ffffff")
	d.p.RoundedRect(x, y, w, h, 3, "1234", "FD")
}

// pill é o selo de estado (texto dentro do preenchimento, no branco ou quase preto conforme o fundo).
func (d *doc) pill(x, y, w float64, status string) {
	c := chartStatusColor(status)
	d.fill(c)
	d.p.RoundedRect(x, y, w, 4.6, 2.3, "1234", "F")
	d.text(inkOn(c), "B", 6.8)
	d.at(x, y, w, 4.6, StatusLabel(status), "C")
}

// icon desenha o símbolo do estado geral num círculo: ✓, ! ou ✕.
func (d *doc) icon(cx, cy, r float64, kind, color string) {
	p := d.p
	d.fill(color)
	p.Circle(cx, cy, r, "F")
	d.draw("#ffffff")
	p.SetLineWidth(0.9)
	p.SetLineCapStyle("round")
	p.SetLineJoinStyle("round")
	switch kind {
	case "ok":
		p.Line(cx-r*0.42, cy+r*0.02, cx-r*0.1, cy+r*0.34)
		p.Line(cx-r*0.1, cy+r*0.34, cx+r*0.45, cy-r*0.32)
	case "warn":
		p.Line(cx, cy-r*0.45, cx, cy+r*0.1)
		d.fill("#ffffff")
		p.Circle(cx, cy+r*0.42, 0.45, "F")
	default:
		p.Line(cx-r*0.35, cy-r*0.35, cx+r*0.35, cy+r*0.35)
		p.Line(cx+r*0.35, cy-r*0.35, cx-r*0.35, cy+r*0.35)
	}
	p.SetLineWidth(0.2)
}

type col struct {
	head  string
	w     float64
	align string
}

// table desenha uma tabela listrada, com quebra de linha por célula, e repete o cabeçalho ao mudar de página. Uma
// célula "@status:<estado>" vira o selo do estado; "@dot:<cor>|<texto>" vira um ponto colorido com o texto.
func (d *doc) table(cols []col, rows [][]string) {
	p := d.p
	total := 0.0
	for _, c := range cols {
		total += c.w
	}
	head := func() {
		y := p.GetY()
		d.fill(mix(d.b.Bg, "#ffffff", 0.35))
		p.RoundedRect(left, y, total, 6.5, 1.8, "1234", "F")
		d.text(d.b.Muted, "B", 7)
		x := left
		for _, c := range cols {
			d.at(x+1.5, y, c.w-3, 6.5, c.head, c.align)
			x += c.w
		}
		p.SetY(y + 6.5)
	}
	d.room(14)
	head()
	for n, row := range rows {
		lines := 1
		wrapped := make([][]string, len(row))
		for i, c := range cols {
			txt := row[i]
			if strings.HasPrefix(txt, "@status:") {
				continue
			}
			w := c.w - 3
			if strings.HasPrefix(txt, "@dot:") {
				_, txt, _ = strings.Cut(strings.TrimPrefix(txt, "@dot:"), "|")
				w -= 3.5
			}
			d.text(d.b.Text, "", 8)
			l := d.wrap(d.tr(txt), w)
			if len(l) == 0 {
				l = []string{""}
			}
			if len(l) > 3 {
				l = append(l[:2], l[2]+"...")
			}
			wrapped[i] = l
			if len(l) > lines {
				lines = len(l)
			}
		}
		h := float64(lines)*4 + 3
		if p.GetY()+h > bottom {
			p.AddPage()
			head()
		}
		y0 := p.GetY()
		x := left
		for i, c := range cols {
			cell := row[i]
			switch {
			case strings.HasPrefix(cell, "@status:"):
				pw := math.Min(c.w-3, 22)
				d.pill(x+(c.w-pw)/2, y0+1.2, pw, strings.TrimPrefix(cell, "@status:"))
			default:
				tx := x + 1.5
				if strings.HasPrefix(cell, "@dot:") {
					color, _, _ := strings.Cut(strings.TrimPrefix(cell, "@dot:"), "|")
					d.fill(color)
					p.Circle(tx+1, y0+1.5+2, 1, "F")
					tx += 3.5
				}
				d.text(d.b.Text, "", 8)
				for k, ln := range wrapped[i] {
					p.SetXY(tx, y0+1.5+float64(k)*4)
					p.CellFormat(x+c.w-1.5-tx, 4, ln, "", 0, c.align, false, 0, "")
				}
			}
			x += c.w
		}
		if n < len(rows)-1 {
			d.draw(mix(d.b.Border, "#ffffff", 0.3))
			p.SetLineWidth(0.15)
			p.Line(left+1.5, y0+h, left+total-1.5, y0+h)
		}
		p.SetY(y0 + h)
	}
}

func (d *doc) bytes() ([]byte, error) {
	var buf bytes.Buffer
	if err := d.p.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---------------------------------------------------------------- blocos do resumo

func (dl Daily) overallKind() string {
	switch dl.Overall {
	case "fail":
		return "fail"
	case "warn":
		return "warn"
	}
	return "ok"
}

func plural(n int, um, varios string) string {
	if n == 1 {
		return "1 " + um
	}
	return strconv.Itoa(n) + " " + varios
}

type kpi struct{ label, value, sub, dot string }

func (d *doc) kpis(items []kpi) {
	p := d.p
	gap := 3.5
	w := (width - gap*float64(len(items)-1)) / float64(len(items))
	y := p.GetY()
	for i, k := range items {
		x := left + float64(i)*(w+gap)
		d.card(x, y, w, 21)
		d.text(d.b.Muted, "", 7.5)
		d.at(x+4, y+3, w-8, 4, k.label, "L")
		vx := x + 4
		if k.dot != "" {
			d.fill(k.dot)
			p.Circle(vx+1.3, y+11.6, 1.3, "F")
			vx += 4
		}
		d.text(d.b.Text, "X", 16)
		d.at(vx, y+8, w-8, 7.5, k.value, "L")
		d.text(d.b.Muted, "", 6.8)
		d.at(x+4, y+15.5, w-8, 3.5, d.fit(k.sub, w-8), "L")
	}
	p.SetY(y + 25)
}

func (d *doc) attention(items []string, kind string) {
	if len(items) == 0 {
		return
	}
	p := d.p
	color := stCritical
	if kind == "warn" {
		color = stWarn
	}
	d.text(d.b.Text, "", 8.3)
	var lines [][]string
	h := 10.0
	for _, a := range items {
		l := d.wrap(d.tr(a), width-16)
		lines = append(lines, l)
		h += float64(len(l))*4.2 + 1
	}
	d.room(h + 2)
	y := p.GetY()
	d.fill(mix(color, "#ffffff", 0.9))
	p.RoundedRect(left, y, width, h, 2.5, "1234", "F")
	d.text(d.b.Text, "B", 9.5)
	d.at(left+6, y+2.5, 100, 5, "Precisa de atenção", "L")
	cy := y + 9
	for _, l := range lines {
		d.fill(color)
		p.Circle(left+7.5, cy+2, 0.9, "F")
		d.text(d.b.Text, "", 8.3)
		for _, s := range l {
			p.SetXY(left+10, cy)
			p.CellFormat(width-16, 4.2, s, "", 0, "L", false, 0, "")
			cy += 4.2
		}
		cy++
	}
	p.SetY(y + h + 2)
}

func (d *doc) legend(x, y float64, items [][2]string) float64 {
	for _, it := range items {
		d.fill(it[1])
		d.p.RoundedRect(x, y+0.9, 2.8, 2.8, 0.7, "1234", "F")
		d.text(d.b.Muted, "", 7.3)
		w := d.p.GetStringWidth(d.tr(it[0]))
		d.at(x+4, y, w+1, 4.6, it[0], "L")
		x += 4 + w + 5
	}
	return x
}

// niceMax arredonda o topo do eixo para 1, 2 ou 5 × 10^n e devolve o passo das marcas.
func niceMax(v float64, ticks int) (float64, float64) {
	if v <= 0 {
		return float64(ticks), 1
	}
	raw := v / float64(ticks)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	if step < 1 {
		step = 1
	}
	return step * math.Ceil(v/step), step
}

// historyChart: colunas empilhadas por estado, uma por dia.
func (d *doc) historyChart(h []DayStat) {
	p := d.p
	const plotH = 42.0
	d.room(plotH + 22)
	y := p.GetY()
	d.legend(left, y, [][2]string{{"Sucesso", stGood}, {"Com avisos", stWarn}, {"Falhas", stCritical}, {"Perdidos", stSerious}})
	top := y + 8
	max := 0
	for _, x := range h {
		if n := x.Finished(); n > max {
			max = n
		}
	}
	if max == 0 {
		d.text(d.b.Muted, "", 8.5)
		d.at(left, top+plotH/2-3, width, 6, "Nenhuma execução no período.", "C")
		p.SetY(top + plotH + 8)
		return
	}
	ymax, step := niceMax(float64(max), 4)
	x0 := left + 9
	pw := width - 9
	base := top + plotH
	scale := plotH / ymax
	d.text(d.b.Muted, "", 6.8)
	p.SetLineWidth(0.15)
	for v := 0.0; v <= ymax+0.001; v += step {
		yy := base - v*scale
		d.draw(mix(d.b.Border, "#ffffff", 0.2))
		if v == 0 {
			d.draw(mix(d.b.Muted, "#ffffff", 0.45))
		}
		p.Line(x0, yy, x0+pw, yy)
		d.at(left, yy-2, 7.5, 4, strconv.Itoa(int(v)), "R")
	}
	band := pw / float64(len(h))
	bw := math.Min(6.3, band*0.62)
	maxIdx, lastIdx := 0, len(h)-1
	for i, x := range h {
		if x.Finished() > h[maxIdx].Finished() {
			maxIdx = i
		}
	}
	for i, x := range h {
		cx := x0 + band*float64(i) + band/2
		segs := []struct {
			n int
			c string
		}{{x.OK, stGood}, {x.Warning, stWarn}, {x.Failed, stCritical}, {x.Missed, stSerious}}
		yy := base
		topSeg := -1
		for k, s := range segs {
			if s.n > 0 {
				topSeg = k
			}
		}
		for k, s := range segs {
			if s.n == 0 {
				continue
			}
			sh := float64(s.n) * scale
			d.fill(s.c)
			if k == topSeg {
				r := math.Min(1, sh/2)
				p.RoundedRect(cx-bw/2, yy-sh, bw, sh, r, "12", "F")
			} else {
				p.Rect(cx-bw/2, yy-sh+0.5, bw, sh-0.5, "F") // 0,5 mm do fundo separa os segmentos
			}
			yy -= sh
		}
		// rótulo só no pico e no último dia (o eixo carrega o resto)
		if (i == maxIdx || i == lastIdx) && x.Finished() > 0 {
			d.text(d.b.Text, "B", 7)
			d.at(cx-6, yy-4.6, 12, 4, strconv.Itoa(x.Finished()), "C")
		}
		d.text(d.b.Muted, "", 6.5)
		lbl := x.Day.Format("02/01")
		if len(h) > 16 && i%2 == 1 && i != lastIdx {
			lbl = ""
		}
		d.at(cx-band/2, base+1.2, band, 4, lbl, "C")
	}
	p.SetY(base + 8)
}

// wrap quebra o texto (já traduzido para a codificação da fonte, 1 byte por caractere) em linhas que cabem em w mm.
// (SplitText da biblioteca não aceita texto traduzido: ele itera por runas.)
func (d *doc) wrap(s string, w float64) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		cur := ""
		flush := func() {
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
		}
		for _, word := range strings.Fields(para) {
			for d.p.GetStringWidth(word) > w && len(word) > 1 { // palavra maior que a coluna: corta por caracteres
				n := len(word)
				for n > 1 && d.p.GetStringWidth(word[:n]) > w {
					n--
				}
				flush()
				lines = append(lines, word[:n])
				word = word[n:]
			}
			try := word
			if cur != "" {
				try = cur + " " + word
			}
			if d.p.GetStringWidth(try) <= w {
				cur = try
			} else {
				flush()
				cur = word
			}
		}
		flush()
	}
	return lines
}
