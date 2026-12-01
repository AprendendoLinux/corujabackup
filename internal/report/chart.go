package report

// Gráficos do e-mail em PNG: os clientes de e-mail (Gmail, Outlook) não mostram SVG nem rodam script, então os gráficos
// vão como imagens embutidas (cid:), desenhadas aqui em resolução maior e reduzidas (bordas suaves), com as mesmas cores
// do PDF.

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	"golang.org/x/image/draw"
	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const superSample = 3

func hexColor(h string) color.RGBA {
	r, g, b := rgb(h)
	return color.RGBA{uint8(r), uint8(g), uint8(b), 255}
}

func face(bold bool, size float64) xfont.Face {
	data := goregular.TTF
	if bold {
		data = gobold.TTF
	}
	f, err := opentype.Parse(data)
	if err != nil {
		return nil
	}
	fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: xfont.HintingNone})
	if err != nil {
		return nil
	}
	return fc
}

// drawText escreve centralizado em x (align 0), à esquerda (-1) ou à direita (1), com a linha de base em y.
func drawText(img draw.Image, s string, x, y int, f xfont.Face, c color.Color, align int) {
	if f == nil {
		return
	}
	d := &xfont.Drawer{Dst: img, Src: image.NewUniform(c), Face: f}
	w := d.MeasureString(s).Ceil()
	switch align {
	case 0:
		x -= w / 2
	case 1:
		x -= w
	}
	d.Dot = fixed.P(x, y)
	d.DrawString(s)
}

func downscale(big *image.RGBA, w, h int) []byte {
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(small, small.Bounds(), big, big.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	_ = png.Encode(&buf, small)
	return buf.Bytes()
}

// statusSlices são as fatias da rosca, na ordem de exibição.
func statusSlices(c Counts) []struct {
	n   int
	col string
} {
	return []struct {
		n   int
		col string
	}{{c.OK, stGood}, {c.Warning, stWarn}, {c.Failed, stCritical}, {c.Missed, stSerious}, {c.Running, "#9c9c9c"}}
}

// SuccessRate é a fração de execuções concluídas (com ou sem aviso) entre as que chegaram a um resultado; -1 sem dados.
func (c Counts) SuccessRate() float64 {
	done := c.OK + c.Warning + c.Failed + c.Missed
	if done == 0 {
		return -1
	}
	return float64(c.OK+c.Warning) / float64(done)
}

// Total é o número de execuções.
func (c Counts) Total() int { return c.OK + c.Warning + c.Failed + c.Missed + c.Running }

// DonutPNG desenha a distribuição por estado (rosca) com a taxa de sucesso no centro. size = lado em pixels.
func DonutPNG(c Counts, b Brand, size int) []byte {
	S := size * superSample
	img := image.NewRGBA(image.Rect(0, 0, S, S))
	cx, cy := float64(S)/2, float64(S)/2
	rOut, rIn := float64(S)/2-2, float64(S)/2*0.62
	total := c.Total()
	bg := hexColor(mix(b.Border, "#ffffff", 0.3))
	gap := 0.012 // separação entre fatias, em voltas
	type arc struct {
		from, to float64
		col      color.RGBA
	}
	var arcs []arc
	if total > 0 {
		pos := 0.0
		for _, sl := range statusSlices(c) {
			if sl.n == 0 {
				continue
			}
			f := float64(sl.n) / float64(total)
			a := arc{pos, pos + f, hexColor(sl.col)}
			if f < 1 {
				a.from += gap / 2
				a.to -= gap / 2
			}
			arcs = append(arcs, a)
			pos += f
		}
	}
	for y := 0; y < S; y++ {
		for x := 0; x < S; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Hypot(dx, dy)
			if d > rOut || d < rIn {
				continue
			}
			// ângulo a partir do topo, no sentido horário, em voltas (0..1)
			t := math.Atan2(dx, -dy) / (2 * math.Pi)
			if t < 0 {
				t++
			}
			col := bg
			for _, a := range arcs {
				if t >= a.from && t < a.to {
					col = a.col
					break
				}
			}
			img.SetRGBA(x, y, col)
		}
	}
	rate := c.SuccessRate()
	label := "—"
	if rate >= 0 {
		label = fmt.Sprintf("%.0f%%", rate*100)
	}
	drawText(img, label, int(cx), int(cy)+S/18, face(true, float64(S)/6.2), hexColor(b.Text), 0)
	drawText(img, "sucesso", int(cx), int(cy)+S/18+S/9, face(false, float64(S)/14), hexColor(b.Muted), 0)
	return downscale(img, size, size)
}

// HistoryPNG desenha as execuções por dia (barras empilhadas por estado), com os dias embaixo. w×h em pixels.
func HistoryPNG(hist []DayStat, b Brand, w, h int) []byte {
	W, H := w*superSample, h*superSample
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
	small := face(false, float64(10*superSample))
	left, right, top, bottom := 28*superSample, 6*superSample, 10*superSample, 22*superSample
	plotW, plotH := W-left-right, H-top-bottom
	maxV := 1
	for _, d := range hist {
		if n := d.Finished(); n > maxV {
			maxV = n
		}
	}
	top2, step := niceMax(float64(maxV), 4)
	grid := hexColor(mix(b.Border, "#ffffff", 0.2))
	muted := hexColor(b.Muted)
	for v := 0.0; v <= top2+0.001; v += step {
		y := top + plotH - int(v/top2*float64(plotH))
		for x := left; x < left+plotW; x++ {
			img.SetRGBA(x, y, grid)
			img.SetRGBA(x, y+1, grid)
		}
		drawText(img, fmt.Sprintf("%.0f", v), left-6*superSample, y+4*superSample, small, muted, 1)
	}
	n := len(hist)
	if n == 0 {
		return downscale(img, w, h)
	}
	slot := float64(plotW) / float64(n)
	barW := int(slot * 0.62)
	for i, d := range hist {
		x0 := left + int(slot*float64(i)+(slot-float64(barW))/2)
		y := top + plotH
		for _, part := range []struct {
			n   int
			col string
		}{{d.OK, stGood}, {d.Warning, stWarn}, {d.Failed, stCritical}, {d.Missed, stSerious}} {
			if part.n == 0 {
				continue
			}
			hgt := int(float64(part.n) / top2 * float64(plotH))
			draw.Draw(img, image.Rect(x0, y-hgt, x0+barW, y), image.NewUniform(hexColor(part.col)), image.Point{}, draw.Src)
			y -= hgt
			// separador branco entre os segmentos
			draw.Draw(img, image.Rect(x0, y, x0+barW, y+superSample), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
		}
		if i%2 == 0 || n <= 8 {
			drawText(img, d.Day.Format("02/01"), x0+barW/2, H-7*superSample, small, muted, 0)
		}
	}
	return downscale(img, w, h)
}
