package notify

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/report"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const (
	maxLogBytes = 4 << 20  // um log anexado: até 4 MiB (as linhas mais recentes)
	maxZipBytes = 20 << 20 // o zip dos logs do ciclo: até 20 MiB de texto
)

// runLogLines devolve o log da execução ("HH:MM:SS nível texto"), e o das etapas, se for um job com várias etapas.
func (s *Service) runLogLines(ctx context.Context, run store.Run, loc *time.Location) []string {
	var out []string
	add := func(r store.Run, prefix string) {
		logs, err := s.Store.RunLogs(ctx, r.ID)
		if err != nil {
			return
		}
		for _, l := range logs {
			lvl := ""
			if l.Level == "warn" {
				lvl = "AVISO "
			} else if l.Level == "error" {
				lvl = "ERRO "
			}
			out = append(out, prefix+l.At.In(loc).Format("15:04:05")+" "+lvl+l.Text)
		}
	}
	if run.ID == 0 {
		return nil
	}
	add(run, "")
	if steps, err := s.Store.RunsOfGroup(ctx, run.UID); err == nil {
		for _, st := range steps {
			out = append(out, "", "--- etapa: "+st.JobName+" ("+st.Status+") ---")
			add(st, "")
		}
	}
	return out
}

func tail(lines []string, n int) []string {
	if len(lines) > n {
		return lines[len(lines)-n:]
	}
	return lines
}

// capLines mantém as linhas mais recentes que cabem em max bytes (avisando o corte no começo).
func capLines(lines []string, max int) []string {
	total := 0
	for i := len(lines) - 1; i >= 0; i-- {
		total += len(lines[i]) + 1
		if total > max {
			return append([]string{fmt.Sprintf("[... %d linha(s) mais antigas omitidas: veja o log completo no Histórico]", i+1)}, lines[i+1:]...)
		}
	}
	return lines
}

var unsafeName = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]+`)

// fileName deixa um nome de job seguro para nome de arquivo (Windows incluído).
func fileName(s string) string {
	s = strings.TrimSpace(unsafeName.ReplaceAllString(s, "-"))
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	if s == "" {
		s = "job"
	}
	return s
}

func fileStamp(r *store.Run, loc *time.Location) string {
	t := r.CreatedAt
	if r.StartedAt != nil {
		t = *r.StartedAt
	} else if r.ScheduledFor != nil {
		t = *r.ScheduledFor
	}
	return t.In(loc).Format("2006-01-02 15h04")
}

func logHeader(r store.Run, loc *time.Location) string {
	h := fmt.Sprintf("Job: %s\nAgente: %s\nEstado: %s\n", r.JobName, r.AgentName, report.StatusLabel(r.Status))
	if r.StartedAt != nil {
		h += "Início: " + r.StartedAt.In(loc).Format("02/01/2006 15:04:05") + "\n"
	}
	if r.FinishedAt != nil {
		h += "Fim: " + r.FinishedAt.In(loc).Format("02/01/2006 15:04:05") + "\n"
	}
	if r.Error != "" {
		h += "Erro: " + r.Error + "\n"
	}
	return h + strings.Repeat("-", 60) + "\n"
}

// logsZip junta num .zip o log de cada execução do ciclo (um arquivo por execução), até maxZipBytes de texto.
func (s *Service) logsZip(ctx context.Context, runs []store.Run, loc *time.Location) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	budget := maxZipBytes
	used := map[string]int{}
	for i := range runs {
		r := runs[i]
		lines := s.runLogLines(ctx, r, loc)
		body := logHeader(r, loc) + strings.Join(capLines(lines, min(maxLogBytes, max(budget, 4096))), "\n") + "\n"
		if budget <= 0 {
			body = logHeader(r, loc) + "[log omitido: o anexo chegou ao limite de tamanho; veja no Histórico]\n"
		}
		budget -= len(body)
		name := fileStamp(&r, loc) + " - " + fileName(r.JobName) + " - " + report.StatusLabel(r.Status)
		if used[name]++; used[name] > 1 {
			name += fmt.Sprintf(" (%d)", used[name])
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name + ".log", Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// detailOf lê do log de uma execução o que o relatório mostra (bancos, pastas, roteador e garantias).
func (s *Service) detailOf(ctx context.Context, runID int64) *report.RunDetail {
	logs, err := s.Store.RunLogs(ctx, runID)
	if err != nil || len(logs) == 0 {
		return nil
	}
	lines := make([]report.LogLine, len(logs))
	for i, l := range logs {
		lines[i] = report.LogLine{Level: l.Level, Text: l.Text}
	}
	d := report.ParseLog(lines)
	return &d
}

// runRow monta a execução para o relatório, com o detalhe lido do log e, num job com várias etapas, cada etapa.
func (s *Service) runRow(ctx context.Context, run store.Run, kind string) report.RunRow {
	row := rowFrom(run, kind)
	row.Detail = s.detailOf(ctx, run.ID)
	if steps, err := s.Store.RunsOfGroup(ctx, run.UID); err == nil && len(steps) > 0 {
		for _, st := range steps {
			sk := ""
			if j, err := s.Store.GetJob(ctx, st.JobID); err == nil && j != nil {
				sk = j.Kind
			}
			sr := rowFrom(st, sk)
			sr.Detail = s.detailOf(ctx, st.ID)
			row.Steps = append(row.Steps, sr)
		}
	}
	return row
}

// jobHistory devolve as últimas execuções terminadas do mesmo job (até 14, a mais antiga primeiro), até esta.
func (s *Service) jobHistory(ctx context.Context, run store.Run, kind string) []report.RunRow {
	runs, err := s.Store.ListRunsOf(ctx, 0, run.JobID, "", time.Time{}, time.Time{}, 40)
	if err != nil {
		return nil
	}
	var out []report.RunRow
	for _, r := range runs {
		if r.ID > run.ID || r.GroupUID != "" {
			continue
		}
		switch r.Status {
		case "ok", "warning", "failed":
		default:
			continue
		}
		out = append(out, rowFrom(r, kind))
		if len(out) == 14 {
			break
		}
	}
	report.SortHistory(out)
	return out
}

// scopedRuns são as execuções (do job principal) do intervalo que o resumo cobre.
func (s *Service) scopedRuns(ctx context.Context, from, to time.Time, p store.RuleParams) []store.Run {
	all, err := s.Store.RunsBetween(ctx, from, to)
	if err != nil {
		return nil
	}
	var runs []store.Run
	for _, r := range all {
		if r.Status != "skipped" { // a pulada não rodou: fora do resumo (0.0.79)
			runs = append(runs, r)
		}
	}
	if !p.Scoped() {
		return runs
	}
	kind := map[int64]string{}
	if jobs, err := s.Store.ListJobs(ctx); err == nil {
		for _, j := range jobs {
			kind[j.ID] = store.CoverKind(j)
		}
	}
	var out []store.Run
	for _, r := range runs {
		if p.Covers(r.AgentID, r.JobID, kind[r.JobID]) {
			out = append(out, r)
		}
	}
	return out
}

// busyRuns conta as execuções do ciclo, cobertas pelo resumo, que ainda estão na fila ou rodando.
func (s *Service) busyRuns(ctx context.Context, from, to time.Time, p store.RuleParams) int {
	n := 0
	for _, r := range s.scopedRuns(ctx, from, to, p) {
		if r.Status == "queued" || r.Status == "running" {
			n++
		}
	}
	return n
}
