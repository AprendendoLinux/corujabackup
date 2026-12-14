package report

// Relatório de uma execução (o aviso "a cada job"): feito para o cliente final, sem log no corpo. Mostra o resultado, os
// números, as garantias (integridade, storage, teste de restauração), a linha do tempo das etapas, o resultado de cada
// banco, as pastas protegidas, o roteador MikroTik e o histórico do job. O log vai só como anexo.

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strings"
	"time"

	"golang.org/x/image/draw"
	xfont "golang.org/x/image/font"
)

type fontDrawer struct{ f xfont.Face }

func (d *fontDrawer) width(s string) int {
	if d.f == nil {
		return 0
	}
	return (&xfont.Drawer{Face: d.f}).MeasureString(s).Ceil()
}

// ---------------------------------------------------------------- dados derivados

// units são as partes do backup: as etapas, num job com várias etapas, ou a própria execução.
func (e RunEvent) units() []RunRow {
	if len(e.Run.Steps) > 0 {
		return e.Run.Steps
	}
	return []RunRow{e.Run}
}

// StepName é o nome curto da etapa ("tokio - Arquivos" → "Arquivos").
func (e RunEvent) StepName(r RunRow) string {
	if p := e.Run.Job + " - "; len(e.Run.Steps) > 0 && strings.HasPrefix(r.Job, p) && len(r.Job) > len(p) {
		return strings.TrimPrefix(r.Job, p)
	}
	return r.Job
}

func detailOf(r RunRow) RunDetail {
	if r.Detail != nil {
		return *r.Detail
	}
	return RunDetail{}
}

// facts resume o que o relatório afirma sobre a execução.
type facts struct {
	units                            []RunRow
	stepsOK, stepsTotal              int
	dbSaved, dbTotal, dbTested, dbOK int
	dbInstances                      int
	integrityOK, integrityTotal      int
	storages                         []string // storages em que ficou, sem repetir
	storageOK, storageFailed         int
	storageVerifiedBy                string
	copiesOK, copiesTotal            int
	restoreFull                      bool
	restoreFailed                    bool
	routers                          int
	paths                            int
	bytesSource                      int64
}

func (e RunEvent) facts() facts {
	f := factsOf(e.units())
	if e.Run.BytesSource > 0 {
		f.bytesSource = e.Run.BytesSource
	}
	return f
}

// factsOf soma o que se pode afirmar de um conjunto de partes (etapas ou execuções simples).
func factsOf(units []RunRow) facts {
	f := facts{units: units}
	seen := map[string]bool{}
	for _, u := range f.units {
		f.stepsTotal++
		if u.Status == "ok" || u.Status == "warning" {
			f.stepsOK++
		}
		d := detailOf(u)
		if d.HasDBs() {
			s, t, ts, ok := d.DBCounts()
			f.dbSaved += s
			f.dbTotal += t
			f.dbTested += ts
			f.dbOK += ok
			f.dbInstances++
		}
		if d.RestoreMode == "full" {
			f.restoreFull = true
		}
		if d.RestoreFailed {
			f.restoreFailed = true
		}
		if u.Status == "ok" || u.Status == "warning" {
			f.integrityTotal++
			if d.Integrity != "" {
				f.integrityOK++
			}
		}
		switch u.CloudStatus {
		case "ok":
			f.storageOK++
			if f.storageVerifiedBy == "" {
				f.storageVerifiedBy = u.VerifiedBy
			}
		case "failed":
			f.storageFailed++
		}
		if u.Dest != "" && !seen[u.Dest] {
			seen[u.Dest] = true
			f.storages = append(f.storages, u.Dest)
		}
		f.copiesOK += u.CopiesOK
		f.copiesTotal += u.CopiesTotal
		if d.RouterName != "" {
			f.routers++
		}
		f.paths += len(d.Paths)
		f.bytesSource += u.BytesSource
	}
	return f
}

// Headline é a frase do resultado.
func (e RunEvent) Headline() string {
	switch e.Run.Status {
	case "ok":
		return "Backup concluído com sucesso"
	case "warning":
		return "Backup concluído, com avisos"
	case "failed":
		return "O backup falhou"
	case "missed":
		return "O backup não rodou"
	case "canceled":
		return "Backup cancelado"
	case "skipped":
		return "Execução pulada"
	}
	return StatusLabel(e.Run.Status)
}

// Lead é o parágrafo de abertura, em linguagem simples.
func (e RunEvent) Lead() string {
	r, f := e.Run, e.facts()
	where := "do servidor " + r.Agent
	if r.Kind == "mikrotik" {
		where = "do roteador " + r.Job
	}
	switch r.Status {
	case "ok":
		s := "Todos os dados " + where + " foram copiados, conferidos"
		if len(f.storages) > 0 {
			s += " e guardados em segurança no storage"
		}
		s += "."
		if f.restoreFull && f.dbTested > 0 && f.dbOK == f.dbTested {
			s += fmt.Sprintf(" Para ter certeza de que dá para recuperar, %s restaurad%s num servidor de teste e conferid%s com a origem.", pluralDB(f.dbOK), oa(f.dbOK), oa(f.dbOK))
		}
		return s
	case "warning":
		return "O backup " + where + " foi feito e guardado, mas algum ponto merece atenção. Os detalhes estão abaixo."
	case "failed":
		return "Esta execução não terminou bem: o backup " + where + " pode estar incompleto. Veja abaixo o que aconteceu e o que fazer."
	case "missed":
		return "O backup " + where + " não rodou no horário agendado. Veja abaixo o motivo."
	case "canceled":
		return "O backup " + where + " foi interrompido antes de terminar."
	case "skipped":
		return "Esta execução agendada não rodou porque a anterior do mesmo job ainda estava em andamento. Não é uma falha: o backup em andamento segue normalmente."
	}
	return ""
}

func pluralDB(n int) string {
	if n == 1 {
		return "o banco de dados foi"
	}
	return fmt.Sprintf("os %d bancos de dados foram", n)
}

func oa(n int) string {
	if n == 1 {
		return "o"
	}
	return "os"
}

var weekdayPT = []string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}

// When descreve quando rodou ("quarta-feira, 10/12/2026, das 21:00 às 02:58 do dia 11").
func (e RunEvent) When() string {
	r, loc := e.Run, e.loc()
	start := r.StartedAt
	if start == nil {
		start = r.Scheduled
	}
	if start == nil {
		return ""
	}
	s := start.In(loc)
	out := weekdayPT[s.Weekday()] + ", " + s.Format("02/01/2006")
	if r.FinishedAt == nil {
		return out + ", às " + s.Format("15:04")
	}
	f := r.FinishedAt.In(loc)
	if f.Format("200601021504") == s.Format("200601021504") {
		return out + ", às " + s.Format("15:04")
	}
	if f.Format("20060102") == s.Format("20060102") {
		return out + ", das " + s.Format("15:04") + " às " + f.Format("15:04")
	}
	return out + ", das " + s.Format("15:04") + " às " + f.Format("15:04") + " do dia " + f.Format("02/01")
}

// guarantee é um item da lista "o que foi garantido".
type guarantee struct {
	ok          bool
	title, text string
}

func (e RunEvent) guarantees() []guarantee {
	r, f := e.Run, e.facts()
	var out []guarantee
	if f.stepsTotal > 1 {
		out = append(out, guarantee{f.stepsOK == f.stepsTotal, fmt.Sprintf("%d de %d etapas concluídas", f.stepsOK, f.stepsTotal),
			"Cada parte do backup (arquivos e bancos de dados) é feita e conferida separadamente."})
	}
	if r.Status == "failed" || r.Status == "missed" || r.Status == "canceled" {
		if f.stepsTotal <= 1 {
			return out
		}
	}
	return append(out, f.checks()...)
}

// checks são as conferências (integridade, bancos, restauração, storage e cópias) de um conjunto de execuções.
func (f facts) checks() []guarantee {
	var out []guarantee
	if f.integrityTotal > 0 {
		t := "Cada arquivo de backup foi relido do disco e o código SHA-256 confere com o original: nada se corrompeu na gravação."
		out = append(out, guarantee{f.integrityOK == f.integrityTotal, "Integridade conferida", t})
	}
	if f.dbTotal > 0 {
		out = append(out, guarantee{f.dbSaved == f.dbTotal, fmt.Sprintf("%d de %d bancos de dados salvos", f.dbSaved, f.dbTotal),
			"Cada banco foi exportado por completo e conferido: a quantidade de tabelas no backup é a mesma do servidor."})
	}
	if f.restoreFull && f.dbTested > 0 {
		out = append(out, guarantee{f.dbOK == f.dbTested && !f.restoreFailed, fmt.Sprintf("Teste de restauração real: %d de %d bancos", f.dbOK, f.dbTested),
			"Os bancos foram restaurados de verdade num servidor descartável e conferidos com a origem. É a prova de que o backup volta quando for preciso."})
	}
	if f.storageOK+f.storageFailed > 0 {
		where := strings.Join(f.storages, ", ")
		if where == "" {
			where = "o storage"
		}
		t := "O arquivo foi enviado para " + where + " e relido de lá para confirmar que chegou inteiro"
		if f.storageVerifiedBy != "" {
			t += " (" + f.storageVerifiedBy + ")"
		}
		out = append(out, guarantee{f.storageFailed == 0, "Guardado fora do servidor", t + "."})
	}
	if f.copiesTotal > 0 {
		out = append(out, guarantee{f.copiesOK == f.copiesTotal, fmt.Sprintf("%d de %d cópias extras conferidas", f.copiesOK, f.copiesTotal),
			"Além do storage principal, o backup tem cópias em outros lugares, também conferidas."})
	}
	return out
}

// ---------------------------------------------------------------- e-mail

func onColor(hex string) string {
	r, g, b := rgb(hex)
	if (0.2126*float64(r)+0.7152*float64(g)+0.0722*float64(b))/255 > 0.6 {
		return "#111113"
	}
	return "#ffffff"
}

// statusInk é a cor de texto legível de um estado (sobre fundo claro).
func statusInk(s string) string {
	return mix(chartStatusColor(s), "#000000", 0.38)
}

func sectionTitle(b Brand, title, sub string) string {
	s := fmt.Sprintf(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="margin:34px 0 14px"><tr><td style="border-left:3px solid %s;padding:1px 0 1px 11px"><div style="font-size:16px;font-weight:700;color:%s;letter-spacing:-0.2px">%s</div>`, b.Primary, b.Text, esc(title))
	if sub != "" {
		s += fmt.Sprintf(`<div style="font-size:12.5px;color:%s;margin-top:2px">%s</div>`, b.Muted, esc(sub))
	}
	return s + `</td></tr></table>`
}

func tile(b Brand, label, value, sub string, pos int) string {
	pad := "0 4px"
	switch pos {
	case 0:
		pad = "0 6px 0 0"
	case 3:
		pad = "0 0 0 6px"
	}
	return fmt.Sprintf(`<td class="cb-tile" width="25%%" valign="top" style="padding:%s"><div style="background:#ffffff;border:1px solid %s;border-radius:12px;padding:14px 14px 13px">`+
		`<div style="font-size:10.5px;font-weight:600;text-transform:uppercase;letter-spacing:0.6px;color:%s">%s</div>`+
		`<div style="font-size:21px;font-weight:700;color:%s;letter-spacing:-0.4px;margin-top:6px;line-height:1.15;white-space:nowrap">%s</div>`+
		`<div style="font-size:11.5px;color:%s;margin-top:4px;line-height:1.35">%s</div></div></td>`,
		pad, b.Border, b.Muted, esc(label), b.Text, esc(value), b.Muted, esc(sub))
}

func mark(ok bool, size int) string {
	c, g := stGood, "✓"
	if !ok {
		c, g = stCritical, "✕"
	}
	return fmt.Sprintf(`<div style="width:%dpx;height:%dpx;line-height:%dpx;border-radius:%dpx;background:%s;color:%s;text-align:center;font-size:%dpx;font-weight:700">%s</div>`,
		size, size, size, size/2, mix(c, "#ffffff", 0.84), mix(c, "#000000", 0.3), size*6/10, g)
}

// chip é um selo pequeno de texto.
func chip(text, fg, bg string) string {
	return fmt.Sprintf(`<span style="display:inline-block;background:%s;color:%s;border-radius:999px;padding:2px 9px;font-size:11.5px;font-weight:600;white-space:nowrap">%s</span>`, bg, fg, esc(text))
}

func statusChip(s string) string {
	c := chartStatusColor(s)
	return chip(StatusLabel(s), mix(c, "#000000", 0.38), mix(c, "#ffffff", 0.85))
}

// bar é uma barra horizontal proporcional (frac de 0 a 1), feita em tabela para funcionar nos clientes de e-mail.
func bar(frac float64, w int, fill, track string) string {
	fw := int(math.Round(frac * float64(w)))
	if fw < 2 {
		fw = 2
	}
	if fw > w {
		fw = w
	}
	rest := ""
	if w-fw > 0 {
		rest = fmt.Sprintf(`<td width="%d" style="width:%dpx;background:%s;height:6px;font-size:0;line-height:0">&nbsp;</td>`, w-fw, w-fw, track)
	}
	return fmt.Sprintf(`<table role="presentation" cellpadding="0" cellspacing="0" width="%d" style="width:%dpx;border-radius:3px;overflow:hidden"><tr><td width="%d" style="width:%dpx;background:%s;height:6px;font-size:0;line-height:0">&nbsp;</td>%s</tr></table>`, w, w, fw, fw, fill, rest)
}

func timeRange(r RunRow, loc *time.Location) string {
	if r.StartedAt == nil {
		return "—"
	}
	s := r.StartedAt.In(loc).Format("15:04")
	if r.FinishedAt != nil {
		s += " – " + r.FinishedAt.In(loc).Format("15:04")
	}
	return s
}

func kindName(r RunRow) string {
	switch r.Kind {
	case "database":
		return "Banco de dados"
	case "mikrotik":
		return "Roteador MikroTik"
	case "files":
		if r.BackupKind == "incremental" {
			return "Arquivos · incremental"
		}
		return "Arquivos"
	case "group":
		return "Várias etapas"
	}
	return r.KindLabel()
}

func reduction(src, out int64) string {
	if src <= 0 || out <= 0 || out >= src {
		return ""
	}
	return fmt.Sprintf("%.0f%% menor", (1-float64(out)/float64(src))*100)
}

type tileData struct{ label, value, sub string }

// tiles são os quatro números do topo.
func (e RunEvent) tiles() []tileData {
	r, loc, f := e.Run, e.loc(), e.facts()
	volSub := "tamanho do backup"
	if red := reduction(f.bytesSource, r.BytesOut); red != "" {
		volSub = "dados: " + FmtBytes(f.bytesSource) + ", " + red
	}
	durSub := "do início ao fim"
	if r.StartedAt != nil && r.FinishedAt != nil {
		durSub = r.StartedAt.In(loc).Format("15:04") + " → " + r.FinishedAt.In(loc).Format("15:04")
	}
	out := []tileData{{"Volume protegido", FmtBytes(r.BytesOut), volSub}, {"Duração", FmtDuration(r.Duration()), durSub}}
	switch {
	case f.dbTotal > 0:
		inst := "1 instância"
		if f.dbInstances != 1 {
			inst = fmt.Sprintf("%d instâncias", f.dbInstances)
		}
		out = append(out, tileData{"Itens salvos", fmtInt(r.Files), "arquivos e bancos"}, tileData{"Bancos de dados", fmtInt(f.dbTotal), "em " + inst})
	case r.Kind == "mikrotik":
		d := detailOf(r)
		out = append(out, tileData{"Arquivos do roteador", fmtInt(int64(len(d.RouterFiles))), "configuração e backup"}, tileData{"RouterOS", firstNonEmpty(d.RouterOS, "—"), firstNonEmpty(d.RouterBoard, "versão do sistema")})
	default:
		dest := "—"
		if len(f.storages) > 0 {
			dest = "1 storage"
			if len(f.storages) > 1 {
				dest = fmt.Sprintf("%d storages", len(f.storages))
			}
		}
		out = append(out, tileData{"Itens salvos", fmtInt(r.Files), "arquivos e pastas"}, tileData{"Guardado em", dest, firstNonEmpty(strings.Join(f.storages, ", "), "só no servidor")})
	}
	return out
}

// HTML é o e-mail da execução.
func (e RunEvent) HTML() string {
	b, r := e.Brand, e.Run
	var sb strings.Builder

	// topo: o resultado numa faixa clara da cor do estado (verde, amarelo ou vermelho)
	sc := chartStatusColor(r.Status)
	sub := []string{"Servidor " + r.Agent}
	if r.Kind == "mikrotik" {
		sub = []string{"Roteador MikroTik", "backup feito por " + r.Agent}
	}
	if len(r.Steps) > 0 {
		sub = append(sub, fmt.Sprintf("%d etapas", len(r.Steps)))
	}
	fmt.Fprintf(&sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:%s;border:1px solid %s;border-radius:14px"><tr><td style="padding:24px 26px 22px">`, mix(sc, "#ffffff", 0.9), mix(sc, "#ffffff", 0.72))
	fmt.Fprintf(&sb, `<div style="font-size:11px;font-weight:700;letter-spacing:1.4px;text-transform:uppercase;color:%s">Relatório de backup</div>`, statusInk(r.Status))
	fmt.Fprintf(&sb, `<div style="font-size:28px;font-weight:700;letter-spacing:-0.6px;color:%s;margin-top:6px;line-height:1.15">%s</div>`, b.Text, esc(r.Job))
	fmt.Fprintf(&sb, `<div style="font-size:13.5px;color:%s;margin-top:5px">%s</div>`, b.Muted, esc(strings.Join(sub, " · ")))
	fmt.Fprintf(&sb, `<table role="presentation" cellpadding="0" cellspacing="0" style="margin-top:16px"><tr><td style="background:%s;border-radius:999px;padding:7px 16px 7px 8px"><table role="presentation" cellpadding="0" cellspacing="0"><tr>`+
		`<td style="padding-right:9px"><div style="width:22px;height:22px;line-height:22px;border-radius:11px;background:%s;color:%s;text-align:center;font-size:13px;font-weight:700">%s</div></td>`+
		`<td style="font-size:14px;font-weight:700;color:%s">%s</td></tr></table></td></tr></table>`,
		sc, mix(sc, "#ffffff", 0.25), inkOn(sc), statusGlyph(r.Status), inkOn(sc), esc(e.Headline()))
	if w := e.When(); w != "" {
		fmt.Fprintf(&sb, `<div style="font-size:12.5px;color:%s;margin-top:13px">%s</div>`, b.Muted, esc(capitalize(w)))
	}
	sb.WriteString(`</td></tr></table>`)

	if lead := e.Lead(); lead != "" {
		fmt.Fprintf(&sb, `<p style="margin:22px 2px 0;font-size:15px;line-height:1.6;color:%s">%s</p>`, b.Text, esc(lead))
	}

	// números
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:20px 0 0"><tr>`)
	for i, t := range e.tiles() {
		sb.WriteString(tile(b, t.label, t.value, t.sub, i))
	}
	sb.WriteString(`</tr></table>`)

	// o que deu errado (falha ou aviso), em linguagem simples
	e.problemsHTML(&sb)

	// garantias
	sb.WriteString(guaranteesHTML(b, e.guarantees(), "Conferências feitas automaticamente em cada backup"))

	e.detailsHTML(&sb)

	// histórico do job
	if len(e.History) >= 2 {
		sb.WriteString(sectionTitle(b, "Últimas execuções", fmt.Sprintf("Tamanho do backup nas últimas %d execuções deste job", len(e.History))))
		sb.WriteString(`<img src="cid:historico-job" width="584" alt="Tamanho do backup nas últimas execuções" style="display:block;width:100%;max-width:584px;height:auto;border:0">`)
		sb.WriteString(historyLegend(b, e.History))
	}

	if n := e.attachNote(); n != "" {
		sb.WriteString(note(b, n))
	}
	if u := link(b.BaseURL, "/#/historico"); u != "" {
		sb.WriteString(button(b, u, "Abrir no painel"))
	}
	return shellKind(b, e.Subject(), "", "", "", sb.String(), len(b.LogoPNG) > 0)
}

// guaranteesHTML é o quadro "O que foi garantido".
func guaranteesHTML(b Brand, g []guarantee, sub string) string {
	if len(g) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(sectionTitle(b, "O que foi garantido", sub))
	fmt.Fprintf(&sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:%s;border-radius:12px">`, mix(b.Bg, "#ffffff", 0.5))
	for i, it := range g {
		pad := "14px 16px 0"
		if i == len(g)-1 {
			pad = "14px 16px 14px"
		}
		fmt.Fprintf(&sb, `<tr><td width="30" valign="top" style="padding:%s;padding-right:0">%s</td><td valign="top" style="padding:%s;padding-left:12px"><div style="font-size:14px;font-weight:700;color:%s">%s</div><div style="font-size:12.5px;line-height:1.5;color:%s;margin-top:2px">%s</div></td></tr>`,
			pad, mark(it.ok, 24), pad, b.Text, esc(it.title), b.Muted, esc(it.text))
	}
	sb.WriteString(`</table>`)
	return sb.String()
}

// timelineCID é o nome da imagem da linha do tempo no e-mail (no resumo, uma por execução).
func (e RunEvent) timelineCID() string {
	if e.inSummary {
		return fmt.Sprintf("linha-do-tempo-%d", e.Run.ID)
	}
	return "linha-do-tempo"
}

// detailsHTML são as seções do detalhe: linha do tempo e etapas, bancos, arquivos e MikroTik.
func (e RunEvent) detailsHTML(sb *strings.Builder) {
	b, r := e.Brand, e.Run
	if len(r.Steps) > 0 {
		sb.WriteString(sectionTitle(b, "Linha do tempo", "Quando cada etapa rodou e quanto tempo levou"))
		fmt.Fprintf(sb, `<img src="cid:%s" width="584" alt="Linha do tempo das etapas" style="display:block;width:100%%;max-width:584px;height:auto;border:0">`, e.timelineCID())
		sb.WriteString(sectionTitle(b, "Etapas", ""))
		e.stepsTableHTML(sb)
	}
	units := e.units()
	for _, u := range units {
		if d := detailOf(u); d.HasDBs() {
			e.dbBlockHTML(sb, u, d)
		}
	}
	for _, u := range units {
		if d := detailOf(u); len(d.Paths) > 0 {
			e.filesBlockHTML(sb, u, d)
		}
	}
	for _, u := range units {
		if d := detailOf(u); d.RouterName != "" || len(d.RouterFiles) > 0 {
			e.routerBlockHTML(sb, u, d)
		}
	}
}

func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func (e RunEvent) problemsHTML(sb *strings.Builder) {
	b := e.Brand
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
	sb.WriteString(sectionTitle(b, "O que aconteceu", ""))
	for _, p := range ps {
		c := chartStatusColor(p.status)
		fmt.Fprintf(sb, `<div style="margin:0 0 10px;padding:14px 16px;background:%s;border-radius:12px;border-left:4px solid %s">`, mix(c, "#ffffff", 0.9), c)
		if p.where != "" {
			fmt.Fprintf(sb, `<div style="font-size:12px;font-weight:700;text-transform:uppercase;letter-spacing:0.5px;color:%s;margin-bottom:4px">%s</div>`, statusInk(p.status), esc(p.where))
		}
		fmt.Fprintf(sb, `<div style="font-size:13.5px;line-height:1.55;color:%s">%s</div>`, b.Text, esc(clip(p.err, 700)))
		if p.hint != "" {
			fmt.Fprintf(sb, `<div style="margin-top:10px;font-size:13px;line-height:1.55;color:%s"><b>O que fazer:</b> %s</div>`, b.Text, strings.ReplaceAll(esc(p.hint), "\n", "<br>"))
		}
		sb.WriteString(`</div>`)
	}
}

func (e RunEvent) stepsTableHTML(sb *strings.Builder) {
	b, loc := e.Brand, e.loc()
	var max int64
	for _, s := range e.Run.Steps {
		if s.BytesOut > max {
			max = s.BytesOut
		}
	}
	fmt.Fprintf(sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:13px">`)
	sb.WriteString("<tr>" + th(b, "Etapa") + strings.Replace(th(b, "Horário"), "<th ", `<th class="cb-sm-hide" `, 1) + th(b, "Duração") + th(b, "Tamanho") + th(b, "Estado") + "</tr>")
	for _, s := range e.Run.Steps {
		frac := 0.0
		if max > 0 {
			frac = float64(s.BytesOut) / float64(max)
		}
		name := fmt.Sprintf(`<div style="font-weight:700;color:%s">%s</div>`, b.Text, esc(e.StepName(s)))
		if k := kindName(s); !strings.EqualFold(k, e.StepName(s)) {
			name += fmt.Sprintf(`<div style="font-size:11.5px;color:%s">%s</div>`, b.Muted, esc(k))
		}
		size := fmt.Sprintf(`<div style="font-weight:600;color:%s;white-space:nowrap">%s</div><div class="cb-sm-hide" style="margin-top:5px">%s</div>`, b.Text, esc(FmtBytes(s.BytesOut)), bar(frac, 90, seriesBlue, mix(seriesBlue, "#ffffff", 0.85)))
		fmt.Fprintf(sb, `<tr>%s%s%s%s%s</tr>`, td(b, name), strings.Replace(td(b, `<span style="white-space:nowrap">`+esc(timeRange(s, loc))+`</span>`), "<td ", `<td class="cb-sm-hide" `, 1), td(b, `<span style="white-space:nowrap">`+esc(FmtDuration(s.Duration()))+`</span>`), td(b, size), td(b, statusChip(s.Status)))
	}
	sb.WriteString(`</table>`)
}

func (e RunEvent) dbBlockHTML(sb *strings.Builder, u RunRow, d RunDetail) {
	b := e.Brand
	saved, total, tested, ok := d.DBCounts()
	title := "Bancos de dados"
	if len(e.Run.Steps) > 0 {
		title = "Bancos de dados · " + e.StepName(u)
	}
	var subParts []string
	if el := d.EngineLabel(); el != "" {
		subParts = append(subParts, el)
	}
	subParts = append(subParts, fmt.Sprintf("%d de %d bancos salvos", saved, total))
	if tested > 0 {
		subParts = append(subParts, fmt.Sprintf("%d restaurados no teste", ok))
	}
	subParts = append(subParts, FmtBytes(u.BytesOut)+" compactado")
	sb.WriteString(sectionTitle(b, title, strings.Join(subParts, " · ")))
	full := d.RestoreMode == "full"
	good := func(x DBResult) bool {
		return x.Saved && x.Warn == "" && (!full || x.Restore == "ok" || x.Restore == "retry")
	}
	rows := d.DBs
	if e.compact {
		// resumo grande: os bancos sem ressalva viram uma lista de nomes; a tabela fica só com os que precisam de atenção
		var names []string
		rows = nil
		for _, x := range d.DBs {
			if good(x) {
				names = append(names, x.Name)
			} else {
				rows = append(rows, x)
			}
		}
		if len(names) > 0 {
			what := plural(len(names), "banco salvo e conferido", "bancos salvos e conferidos")
			if full {
				what = plural(len(names), "banco salvo e restaurado no teste", "bancos salvos e restaurados no teste")
			}
			fmt.Fprintf(sb, `<p style="margin:0 2px 10px;font-size:12.5px;line-height:1.6;color:%s"><span class="cbk">✓ %s:</span> %s.</p>`, b.Muted, what, esc(strings.Join(names, ", ")))
		}
		if len(rows) == 0 {
			return
		}
	}
	var max int64
	for _, x := range rows {
		if x.Bytes > max {
			max = x.Bytes
		}
	}
	// estilos por classe (definidos no <head> do e-mail): a tabela de um servidor com centenas de bancos cabe no
	// limite de tamanho do Gmail (~102 KB, acima disso ele corta a mensagem)
	sb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" class="cbd">`)
	hd := func(label, align, class string) string {
		return fmt.Sprintf(`<th align="%s"%s>%s</th>`, align, class, label)
	}
	// no celular a coluna das tabelas some e os títulos ficam curtos
	head := hd("Banco", "left", "") + hd("Tamanho", "left", "") + hd("Tabelas", "right", ` class="cb-sm-hide"`) + hd("Backup", "left", "")
	if full {
		head += hd(`<span class="cb-sm-hide">Restauração</span><span class="cb-sm-show" style="display:none">Teste</span>`, "left", "")
	}
	sb.WriteString("<tr>" + head + "</tr>")
	okTxt := func(t string) string { return `<span class="cbk">✓<span class="cb-sm-hide"> ` + t + `</span></span>` }
	badTxt := func(t string) string { return `<span class="cbx">✕<span class="cb-sm-hide"> ` + t + `</span></span>` }
	cols := "4"
	if full {
		cols = "5"
	}
	for _, x := range rows {
		size := "—"
		if x.Saved {
			pct := 0
			if max > 0 {
				pct = int(math.Round(float64(x.Bytes) / float64(max) * 100))
			}
			if pct < 3 {
				pct = 3
			}
			size = fmt.Sprintf(`%s<div class="cbt cb-sm-hide"><div class="cbf" style="width:%d%%"></div></div>`, esc(FmtBytes(x.Bytes)), pct)
		}
		bk := okTxt("salvo")
		switch {
		case !x.Saved:
			bk = badTxt("não salvo")
		case x.Warn != "":
			bk = `<span class="cbw">!<span class="cb-sm-hide"> com aviso</span></span>`
		}
		fmt.Fprintf(sb, `<tr><td class="cbn">%s</td><td>%s</td><td class="cbr cb-sm-hide">%s</td><td>%s</td>`, esc(x.Name), size, esc(tablesOf(x)), bk)
		if full {
			rs := `<span class="cbm">—</span>`
			switch x.Restore {
			case "ok":
				rs = okTxt("conferido")
			case "retry":
				rs = okTxt("conferido*")
			case "failed":
				rs = badTxt("falhou")
			}
			sb.WriteString(`<td>` + rs + `</td>`)
		}
		sb.WriteString(`</tr>`)
		if note := firstNonEmpty(x.Err, x.Warn, failedNote(x)); note != "" {
			fmt.Fprintf(sb, `<tr><td colspan="%s" class="cbnote">%s</td></tr>`, cols, esc(clip(note, 300)))
		}
	}
	sb.WriteString(`</table>`)
	for _, x := range rows {
		if x.Restore == "retry" {
			fmt.Fprintf(sb, `<p style="margin:8px 2px 0;font-size:11.5px;color:%s">* restaurado depois dos outros: usa tabelas de outro banco (por exemplo, uma view que consulta outro banco), e por isso precisa que ele exista antes.</p>`, b.Muted)
			break
		}
	}
}

// emailCSS são os estilos por classe do e-mail (as tabelas dos bancos e o celular).
func emailCSS(b Brand) string {
	th := fmt.Sprintf("padding:8px 10px;font-size:11px;font-weight:600;text-transform:uppercase;letter-spacing:.4px;color:%s;background:%s", b.Muted, mix(b.Bg, "#ffffff", 0.4))
	return `<style>` +
		fmt.Sprintf(`.cbd{border-collapse:collapse;font-size:12.5px;border:1px solid %s}`, b.Border) +
		`.cbd th{` + th + `}` +
		fmt.Sprintf(`.cbd td{padding:7px 10px;border-top:1px solid %s;vertical-align:middle;color:%s}`, b.Border, b.Text) +
		`.cbn{font-weight:600;word-break:break-all}.cbr{text-align:right}` +
		fmt.Sprintf(`.cbk{color:%s;font-weight:600;white-space:nowrap}.cbx{color:%s;font-weight:600;white-space:nowrap}.cbw{color:%s;font-weight:600;white-space:nowrap}.cbm{color:%s}`, statusInk("ok"), statusInk("failed"), statusInk("warning"), b.Muted) +
		fmt.Sprintf(`.cbt{width:70px;height:5px;background:%s;border-radius:3px;margin-top:4px}.cbf{height:5px;background:%s;border-radius:3px}`, mix(seriesBlue, "#ffffff", 0.85), seriesBlue) +
		fmt.Sprintf(`.cbd td.cbnote{padding:0 10px 8px;border-top:0;font-size:11.5px;color:%s}`, b.Muted) +
		`@media only screen and (max-width:620px){.cb-tile{display:block!important;width:100%!important;padding:0 0 8px!important}.cb-sm-hide{display:none!important}.cb-sm-show{display:inline!important}.cb-pad{padding:20px 16px 24px!important}}` +
		`</style>`
}

func failedNote(x DBResult) string {
	if x.Restore == "failed" {
		return "Teste de restauração: " + x.RestoreNote
	}
	return ""
}

func tablesOf(x DBResult) string {
	if !x.Saved {
		return "—"
	}
	return fmtInt(int64(x.Tables))
}

func (e RunEvent) filesBlockHTML(sb *strings.Builder, u RunRow, d RunDetail) {
	b := e.Brand
	title := "Arquivos e pastas protegidos"
	if len(e.Run.Steps) > 0 {
		title += " · " + e.StepName(u)
	}
	parts := []string{fmtInt(u.Files) + " itens", FmtBytes(u.BytesOut)}
	if red := reduction(u.BytesSource, u.BytesOut); red != "" {
		parts = append(parts, FmtBytes(u.BytesSource)+" de dados, "+red+" compactado")
	}
	sb.WriteString(sectionTitle(b, title, strings.Join(parts, " · ")))
	sb.WriteString(`<div style="line-height:2.1">`)
	for _, p := range d.Paths {
		fmt.Fprintf(sb, `<span style="display:inline-block;background:%s;border:1px solid %s;color:%s;border-radius:8px;padding:3px 10px;margin:0 6px 4px 0;font-family:%s;font-size:12px;line-height:1.5">%s</span>`,
			mix(b.Bg, "#ffffff", 0.4), b.Border, b.Text, mono, esc(p))
	}
	sb.WriteString(`</div>`)
	if d.Incremental != "" {
		fmt.Fprintf(sb, `<p style="margin:8px 2px 0;font-size:12.5px;color:%s">Backup incremental: %s.</p>`, b.Muted, esc(d.Incremental))
	}
}

func (e RunEvent) routerBlockHTML(sb *strings.Builder, u RunRow, d RunDetail) {
	b := e.Brand
	sb.WriteString(sectionTitle(b, "Roteador MikroTik", strings.Join(nonEmpty(d.RouterName, strings.TrimSpace("RouterOS "+d.RouterOS), d.RouterBoard), " · ")))
	fmt.Fprintf(sb, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:13px;border:1px solid %s;border-radius:12px">`, b.Border)
	for i, f := range d.RouterFiles {
		top := ""
		if i > 0 {
			top = "border-top:1px solid " + b.Border + ";"
		}
		tag := ""
		if f.Sensitive {
			tag = " " + chip("guarde com cuidado", statusInk("warning"), mix(stWarn, "#ffffff", 0.82))
		}
		fmt.Fprintf(sb, `<tr><td style="%spadding:11px 14px"><div style="font-weight:700;color:%s">%s%s</div><div style="font-family:%s;font-size:11.5px;color:%s;margin-top:2px">%s</div></td><td align="right" style="%spadding:11px 14px;white-space:nowrap;color:%s">%s</td></tr>`,
			top, b.Text, esc(f.What), tag, mono, b.Muted, esc(f.Name), top, b.Text, esc(f.Size))
	}
	sb.WriteString(`</table>`)
	fmt.Fprintf(sb, `<p style="margin:8px 2px 0;font-size:12px;color:%s">Com estes arquivos dá para reconstruir o roteador: o export recria a configuração em qualquer equipamento, e o backup binário restaura o mesmo modelo por completo.</p>`, b.Muted)
}

func nonEmpty(v ...string) []string {
	var out []string
	for _, s := range v {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func historyLegend(b Brand, runs []RunRow) string {
	seen := map[string]bool{}
	for _, r := range runs {
		seen[r.Status] = true
	}
	var items []string
	for _, s := range []string{"ok", "warning", "failed", "missed", "canceled"} {
		if seen[s] {
			items = append(items, fmt.Sprintf(`<span style="display:inline-block;width:10px;height:10px;border-radius:3px;background:%s;vertical-align:-1px"></span>&nbsp;%s`, chartStatusColor(s), esc(StatusLabel(s))))
		}
	}
	return fmt.Sprintf(`<p style="margin:6px 2px 0;font-size:12px;color:%s">%s</p>`, b.Muted, strings.Join(items, " &nbsp;&nbsp; "))
}

// Images são os gráficos do e-mail da execução.
func (e RunEvent) Images() []Image {
	var out []Image
	if len(e.Run.Steps) > 0 {
		out = append(out, Image{CID: e.timelineCID(), MIME: "image/png", Data: e.TimelinePNG(584)})
	}
	if len(e.History) >= 2 {
		out = append(out, Image{CID: "historico-job", MIME: "image/png", Data: RunHistoryPNG(e.History, e.loc(), e.Brand, 584, 190)})
	}
	return out
}

// ---------------------------------------------------------------- gráficos (PNG)

func fillRound(img *image.RGBA, x0, y0, x1, y1, r int, c color.RGBA) {
	if x1-x0 < 2*r {
		r = (x1 - x0) / 2
	}
	if y1-y0 < 2*r {
		r = (y1 - y0) / 2
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			dx, dy := 0, 0
			if x < x0+r {
				dx = x0 + r - x
			} else if x >= x1-r {
				dx = x - (x1 - r - 1)
			}
			if y < y0+r {
				dy = y0 + r - y
			} else if y >= y1-r {
				dy = y - (y1 - r - 1)
			}
			if dx*dx+dy*dy > r*r {
				continue
			}
			img.SetRGBA(x, y, c)
		}
	}
}

func white(img *image.RGBA) {
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
}

// tickStep escolhe o passo das marcas de horário (em minutos) para caber umas 6 marcas.
func tickStep(span time.Duration) time.Duration {
	for _, m := range []int{5, 10, 15, 30, 60, 120, 180, 240, 360, 720} {
		if span/time.Duration(m)/time.Minute <= 7 {
			return time.Duration(m) * time.Minute
		}
	}
	return 24 * time.Hour
}

// TimelinePNG desenha as etapas num eixo de horário (uma linha por etapa, a barra na cor do estado).
func (e RunEvent) TimelinePNG(w int) []byte {
	steps := e.Run.Steps
	loc := e.loc()
	rowH, top, axisH := 34, 8, 30
	h := top + rowH*len(steps) + axisH
	S := superSample
	W, H := w*S, h*S
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	white(img)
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
		return downscale(img, w, h)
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
	labelW, rightPad := 150*S, 70*S
	x0, x1 := labelW, W-rightPad
	xOf := func(t time.Time) int {
		return x0 + int(float64(x1-x0)*t.Sub(a).Seconds()/z.Sub(a).Seconds())
	}
	grid := hexColor(mix(e.Border, "#ffffff", 0.35))
	muted := hexColor(e.Muted)
	small := face(false, float64(11*S))
	name := face(true, float64(12.5*float64(S)))
	plotBottom := (top + rowH*len(steps)) * S
	for t := a; !t.After(z); t = t.Add(step) {
		x := xOf(t)
		for y := top * S; y < plotBottom; y++ {
			img.SetRGBA(x, y, grid)
		}
		drawText(img, t.In(loc).Format("15:04"), x, plotBottom+18*S, small, muted, 0)
	}
	for x := x0; x < x1; x++ {
		img.SetRGBA(x, plotBottom, hexColor(mix(e.Muted, "#ffffff", 0.55)))
	}
	text := hexColor(e.Brand.Text)
	for i, s := range steps {
		cy := (top + rowH*i + rowH/2) * S
		drawText(img, clipRunes(e.StepName(s), 20), 0, cy+5*S, name, text, -1)
		if s.StartedAt == nil {
			continue
		}
		end := t1
		if s.FinishedAt != nil {
			end = *s.FinishedAt
		}
		bx0, bx1 := xOf(*s.StartedAt), xOf(end)
		if bx1-bx0 < 4*S {
			bx1 = bx0 + 4*S
		}
		fillRound(img, bx0, cy-8*S, bx1, cy+8*S, 4*S, hexColor(chartStatusColor(s.Status)))
		lbl := FmtDuration(s.Duration())
		d := &fontDrawer{small}
		lw := d.width(lbl)
		if bx1+6*S+lw < W {
			drawText(img, lbl, bx1+6*S, cy+4*S, small, muted, -1)
		} else if bx1-bx0 > lw+12*S {
			drawText(img, lbl, bx1-6*S, cy+4*S, small, hexColor(inkOn(chartStatusColor(s.Status))), 1)
		} else {
			drawText(img, lbl, bx0-6*S, cy+4*S, small, muted, 1)
		}
	}
	return downscale(img, w, h)
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// RunHistoryPNG desenha o tamanho do backup nas últimas execuções (uma barra por execução, na cor do estado).
func RunHistoryPNG(runs []RunRow, loc *time.Location, b Brand, w, h int) []byte {
	S := superSample
	W, H := w*S, h*S
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	white(img)
	var maxB int64
	for _, r := range runs {
		if r.BytesOut > maxB {
			maxB = r.BytesOut
		}
	}
	unit, uname := unitFor(maxB)
	top2, step := niceMax(float64(maxB)/unit, 4)
	if top2 <= 0 {
		top2, step = 1, 1
	}
	left, right, top, bottom := 64*S, 8*S, 20*S, 26*S
	plotW, plotH := W-left-right, H-top-bottom
	small := face(false, float64(11*S))
	bold := face(true, float64(11*S))
	muted := hexColor(b.Muted)
	grid := hexColor(mix(b.Border, "#ffffff", 0.2))
	for v := 0.0; v <= top2+1e-9; v += step {
		y := top + plotH - int(v/top2*float64(plotH))
		for x := left; x < left+plotW; x++ {
			img.SetRGBA(x, y, grid)
		}
		drawText(img, trimNum(v)+" "+uname, left-8*S, y+4*S, small, muted, 1)
	}
	n := len(runs)
	slot := float64(plotW) / float64(n)
	bw := int(math.Min(slot*0.6, 46*float64(S)))
	maxI := 0
	for i, r := range runs {
		if r.BytesOut > runs[maxI].BytesOut {
			maxI = i
		}
	}
	for i, r := range runs {
		cx := left + int(slot*float64(i)+slot/2)
		hgt := int(float64(r.BytesOut) / unit / top2 * float64(plotH))
		if hgt < 2*S {
			hgt = 2 * S
		}
		yb := top + plotH
		fillRound(img, cx-bw/2, yb-hgt, cx+bw/2, yb, 4*S, hexColor(chartStatusColor(r.Status)))
		// a base reta (só o topo arredondado)
		draw.Draw(img, image.Rect(cx-bw/2, yb-min(hgt, 4*S), cx+bw/2, yb), image.NewUniform(hexColor(chartStatusColor(r.Status))), image.Point{}, draw.Src)
		if i == n-1 || i == maxI {
			drawText(img, FmtBytes(r.BytesOut), cx, yb-hgt-6*S, bold, hexColor(b.Text), 0)
		}
		if r.StartedAt != nil && (n <= 10 || i%2 == (n-1)%2) {
			drawText(img, r.StartedAt.In(loc).Format("02/01"), cx, H-8*S, small, muted, 0)
		}
	}
	return downscale(img, w, h)
}

func unitFor(max int64) (float64, string) {
	switch {
	case max >= 1<<40:
		return 1 << 40, "TiB"
	case max >= 1<<30:
		return 1 << 30, "GiB"
	case max >= 1<<20:
		return 1 << 20, "MiB"
	case max >= 1<<10:
		return 1 << 10, "KiB"
	}
	return 1, "B"
}

func trimNum(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.0f", v)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".")
}

// SortHistory deixa as execuções da mais antiga para a mais recente.
func SortHistory(runs []RunRow) {
	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runTime(runs[i]), runTime(runs[j])
		if a == nil || b == nil {
			return runs[i].ID < runs[j].ID
		}
		return a.Before(*b)
	})
}
