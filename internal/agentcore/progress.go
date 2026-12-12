package agentcore

// Andamento detalhado (0.0.60): cada execução tem um Meter que sabe a fase em curso (compactando, conferindo, enviando,
// exportando um banco...), quanto já foi feito, o total (quando conhecido), a velocidade e a estimativa para terminar.
// O Meter viaja no contexto da execução, então qualquer parte do trabalho (o tar, a conferência, o envio ao storage, o
// dump de um banco) informa o andamento sem mudar as assinaturas no caminho. Os envios ao Server são limitados a um por
// segundo; trocar de fase envia na hora.

import (
	"context"
	"io"
	"io/fs"
	"sync"
	"time"
)

// Fases informadas à interface (o texto mostrado fica na interface).
const (
	PhaseArchiving   = "archiving"     // compactando os arquivos
	PhaseCopyFiles   = "copying_files" // backup em pasta: copiando os arquivos abertos para o destino (0.0.73)
	PhaseVerifying   = "verifying"     // conferindo o arquivo gerado no agente
	PhaseUploading   = "uploading"     // enviando ao storage principal
	PhaseRemoteCheck = "remote_check"  // relendo do storage para conferir
	PhaseCopying     = "copying"       // enviando às cópias em outros storages
	PhaseCopyCheck   = "copy_check"    // relendo da cópia para conferir
	PhaseDumping     = "dumping"       // exportando os bancos
	PhaseRestoreTest = "restore_test"  // teste de restauração num servidor descartável
	PhasePacking     = "packing"       // empacotando os dumps / exportações
	PhaseExporting   = "exporting"     // lendo a configuração do roteador
	PhaseStep        = "step"          // job com várias etapas: a etapa em andamento
	// restaurações (0.0.65)
	PhaseFetching     = "fetching"     // buscando o backup no storage (e conferindo o SHA-256)
	PhaseCataloging   = "cataloging"   // montando a lista de arquivos do backup
	PhaseRestoring    = "restoring"    // gravando os arquivos restaurados
	PhaseRestoreDB    = "restoring_db" // restaurando um banco
	PhaseLocating     = "locating"     // procurando os dumps pedidos dentro do backup (0.0.67)
	PhaseCreatingDB   = "creating_db"  // criando o servidor de banco novo (imagem e espera até ficar pronto)
	PhaseSending      = "sending"      // enviando ao navegador (download)
	PhaseRouter       = "router"       // aplicando no roteador MikroTik
	PhaseRebooting    = "rebooting"    // aguardando o roteador reiniciar e voltar
	UnitBytes         = "bytes"
	UnitItems         = "items"
	UnitSteps         = "steps"   // passos de uma sequência (0.0.69): done é quantos já terminaram
	UnitSeconds       = "seconds" // espera com prazo (0.0.69): done é há quanto tempo espera; total, o prazo máximo
	progressEvery     = time.Second
	rateWindowSamples = 15 // velocidade: média dos últimos ~15 s
)

// Snapshot é o estado do andamento num instante.
type ProgressState struct {
	Phase, Detail, Unit string
	Done, Total         int64
	Rate, ETA           int64 // por segundo; segundos
	Pct                 int
	Step, Steps         int
}

type sample struct {
	at   time.Time
	done int64
}

// Meter guarda e informa o andamento de uma execução. Todos os métodos aceitam um Meter nil (não fazem nada), para o
// trabalho poder rodar fora de uma execução (testes, ações avulsas).
type Meter struct {
	send func(ProgressState)
	now  func() time.Time

	mu      sync.Mutex
	st      ProgressState
	samples []sample
	last    time.Time
	sent    bool
}

// NewMeter cria um Meter que entrega o andamento a send (no máximo uma vez por segundo, fora as trocas de fase).
func NewMeter(send func(ProgressState)) *Meter {
	return &Meter{send: send, now: time.Now}
}

type meterKey struct{}

// WithMeter põe o Meter no contexto da execução.
func WithMeter(ctx context.Context, m *Meter) context.Context {
	if m == nil {
		return ctx
	}
	return context.WithValue(ctx, meterKey{}, m)
}

// MeterFrom devolve o Meter da execução (ou nil).
func MeterFrom(ctx context.Context) *Meter {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(meterKey{}).(*Meter)
	return m
}

// Phase começa uma fase nova: zera o andamento e informa na hora. total 0 = ainda desconhecido.
func (m *Meter) Phase(phase, detail, unit string, total int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.st.Phase, m.st.Detail, m.st.Unit, m.st.Done, m.st.Total = phase, detail, unit, 0, max(total, 0)
	m.samples = m.samples[:0]
	m.mu.Unlock()
	m.flush(true)
}

// Detail troca só o detalhe (ex.: o banco em exportação), mantendo o andamento.
func (m *Meter) Detail(detail string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	changed := m.st.Detail != detail
	m.st.Detail = detail
	m.mu.Unlock()
	if changed {
		m.flush(true)
	}
}

// SetTotal informa o total (ex.: quando a medição das origens termina, com a compactação já em curso).
func (m *Meter) SetTotal(total int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.st.Total = max(total, 0)
	m.mu.Unlock()
	m.flush(false)
}

// setTotalIf informa o total só se a fase ainda for phase (a medição em paralelo não mexe na fase seguinte).
func (m *Meter) setTotalIf(phase string, total int64) {
	m.mu.Lock()
	ok := m.st.Phase == phase
	if ok {
		m.st.Total = max(total, 0)
	}
	m.mu.Unlock()
	if ok {
		m.flush(false)
	}
}

// Add soma n ao que já foi feito.
func (m *Meter) Add(n int64) {
	if m == nil || n == 0 {
		return
	}
	m.mu.Lock()
	m.st.Done += n
	m.mu.Unlock()
	m.flush(false)
}

// Set informa o total feito até agora.
func (m *Meter) Set(done int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.st.Done = done
	m.mu.Unlock()
	m.flush(false)
}

// SetStep informa a etapa em andamento de um job com várias etapas.
func (m *Meter) SetStep(i, n int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.st.Step, m.st.Steps = i, n
	m.mu.Unlock()
}

// State devolve o andamento atual (com velocidade, estimativa e percentual calculados).
func (m *Meter) State() ProgressState {
	if m == nil {
		return ProgressState{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked(m.now())
}

func (m *Meter) stateLocked(now time.Time) ProgressState {
	st := m.st
	// janela de amostras para a velocidade (média móvel: um pico não distorce a estimativa)
	m.samples = append(m.samples, sample{now, st.Done})
	for len(m.samples) > 2 && now.Sub(m.samples[0].at) > rateWindowSamples*time.Second {
		m.samples = m.samples[1:]
	}
	if len(m.samples) >= 2 {
		a, b := m.samples[0], m.samples[len(m.samples)-1]
		if dt := b.at.Sub(a.at).Seconds(); dt >= 1 && b.done >= a.done {
			st.Rate = int64(float64(b.done-a.done) / dt)
		}
	}
	if st.Total > 0 {
		done := min(st.Done, st.Total)
		st.Pct = int(done * 100 / st.Total)
		if st.Rate > 0 && done < st.Total {
			st.ETA = (st.Total - done + st.Rate - 1) / st.Rate
		}
	}
	return st
}

func (m *Meter) flush(force bool) {
	now := m.now()
	m.mu.Lock()
	if !force && m.sent && now.Sub(m.last) < progressEvery {
		m.mu.Unlock()
		return
	}
	m.last, m.sent = now, true
	st := m.stateLocked(now)
	m.mu.Unlock()
	if m.send != nil {
		m.send(st)
	}
}

// Reader conta o que passa por r como andamento (em bytes).
func (m *Meter) Reader(r io.Reader) io.Reader {
	if m == nil {
		return r
	}
	return &meterReader{r: r, m: m}
}

// Writer conta o que passa por w como andamento (em bytes).
func (m *Meter) Writer(w io.Writer) io.Writer {
	if m == nil {
		return w
	}
	return &meterWriter{w: w, m: m}
}

type meterReader struct {
	r io.Reader
	m *Meter
}

func (x *meterReader) Read(p []byte) (int, error) {
	n, err := x.r.Read(p)
	x.m.Add(int64(n))
	return n, err
}

type meterWriter struct {
	w io.Writer
	m *Meter
}

func (x *meterWriter) Write(p []byte) (int, error) {
	n, err := x.w.Write(p)
	x.m.Add(int64(n))
	return n, err
}

// Note troca o detalhe sem forçar um envio (ex.: o arquivo sendo compactado agora, que muda a cada instante).
func (m *Meter) Note(detail string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.st.Detail = detail
	m.mu.Unlock()
}

// destProgress traduz o andamento do envio a um storage de rede (gravação e releitura) para o Meter. copy diz se é uma
// cópia em outro storage (fases próprias); where descreve o storage.
func destProgress(m *Meter, copy bool, where string) func(stage string, done, total int64) {
	if m == nil {
		return nil
	}
	var cur string
	return func(stage string, done, total int64) {
		if stage != cur {
			cur = stage
			ph := PhaseUploading
			switch {
			case copy && stage == "verify":
				ph = PhaseCopyCheck
			case copy:
				ph = PhaseCopying
			case stage == "verify":
				ph = PhaseRemoteCheck
			}
			m.Phase(ph, where, UnitBytes, total)
		}
		m.Set(done)
	}
}

// measureSources mede, em paralelo com o backup, quantos bytes de arquivos as origens têm (com as mesmas regras de
// exclusão do backup) e informa o total ao Meter quando termina. Só lê os metadados: o conteúdo não é tocado. Como corre
// à frente da compactação (que lê o conteúdo), o total costuma chegar logo no começo.
// Com unit UnitItems, conta os itens (o backup em pasta mede o andamento por item).
func measureSources(ctx context.Context, m *Meter, phase, unit string, job FilesJob, hostRoot, backupDir, dest, prefix string) {
	if m == nil {
		return
	}
	var total int64
	var res Result
	err := walkSources(ctx, job, hostRoot, backupDir, dest, prefix, "medindo", Hooks{}, &res, func(_, _ string, info fs.FileInfo, _ string) error {
		switch {
		case unit == UnitItems:
			total++
		case info.Mode().IsRegular():
			total += info.Size()
		}
		return nil
	})
	if err == nil && ctx.Err() == nil {
		m.setTotalIf(phase, total)
	}
}
