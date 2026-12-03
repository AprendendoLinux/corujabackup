package agentcore

// Backup em blocos (0.0.28): o .tar.gz é gravado como uma sequência de membros gzip independentes de ~64 MiB (sem
// comprimir), cada um começando e terminando na divisa entre itens do tar. Continua sendo um .tar.gz comum (tar -xzf,
// gzip -t e qualquer leitor de gzip leem os membros em sequência), mas a restauração de poucos arquivos lê só os blocos
// onde eles estão: um trecho do arquivo, local ou na nuvem. O custo é desprezível (o gzip recomeça o dicionário a
// cada bloco: ~0,1% maior). O catálogo guarda a posição e o SHA-256 de cada bloco e o bloco de cada item.

import (
	"encoding/hex"
	"io"
	"os"
	"runtime"
	"strconv"

	"github.com/klauspost/pgzip"
)

// Compressão em paralelo (0.0.48): cada bloco continua sendo um membro gzip comum, mas comprimido em pedaços de 1 MiB por
// vários núcleos ao mesmo tempo (cada pedaço usa o fim do anterior como dicionário, então a taxa quase não muda). O
// formato do arquivo é o mesmo: os leitores antigos e o tar -xzf leem igual.
const gzChunk = 1 << 20

// Threads é quantos núcleos a compressão e a conferência usam: metade dos núcleos da máquina (de 1 a 8), para o backup não
// disputar a CPU com os serviços dela. CORUJA_THREADS (no ambiente ou no arquivo de configuração do agente) muda o valor.
var Threads = threadsFrom(os.Getenv("CORUJA_THREADS"), runtime.NumCPU())

func threadsFrom(env string, cpus int) int {
	if n, err := strconv.Atoi(env); err == nil && n > 0 {
		return min(n, 64)
	}
	return max(1, min(cpus/2, 8))
}

var blockTarget int64 = 64 << 20 // variável só para os testes gerarem vários blocos com arquivos pequenos

type blockGz struct {
	out    *countingWriter // saída comprimida: out.n é a posição no arquivo
	h      *asyncHash      // SHA-256 do bloco atual (bytes comprimidos)
	mw     io.Writer
	zw     *pgzip.Writer
	start  int64
	raw    int64
	target int64
	blocks []Block
}

func newBlockGz(out *countingWriter, target int64) *blockGz {
	b := &blockGz{out: out, h: newAsyncHash(), target: target}
	b.mw = blockSink{b}
	b.zw, _ = pgzip.NewWriterLevel(b.mw, pgzip.DefaultCompression)
	b.setThreads()
	return b
}

func (b *blockGz) Write(p []byte) (int, error) {
	n, err := b.zw.Write(p)
	b.raw += int64(n)
	return n, err
}

// full diz se o bloco atual já passou do tamanho alvo (o próximo item começa num bloco novo).
func (b *blockGz) full() bool { return b.raw >= b.target }

// current é o número (1 = o primeiro) do bloco que está recebendo os dados.
func (b *blockGz) current() int { return len(b.blocks) + 1 }

// cut fecha o bloco atual e abre o próximo. Só pode ser chamado na divisa entre itens do tar.
func (b *blockGz) cut() error {
	if b.raw == 0 {
		return nil
	}
	if err := b.zw.Close(); err != nil {
		return err
	}
	b.blocks = append(b.blocks, Block{O: b.start, E: b.out.n, H: hex.EncodeToString(b.h.Sum())})
	b.h = newAsyncHash()
	b.start, b.raw = b.out.n, 0
	b.zw.Reset(b.mw)
	b.setThreads()
	return nil
}

// blockSink grava a saída comprimida e alimenta o hash do bloco atual (que muda a cada corte).
type blockSink struct{ b *blockGz }

func (s blockSink) Write(p []byte) (int, error) {
	n, err := s.b.out.Write(p)
	_, _ = s.b.h.Write(p[:n])
	return n, err
}

// setThreads aplica a concorrência (o Reset do pgzip volta ao padrão, que é usar todos os núcleos).
func (b *blockGz) setThreads() { _ = b.zw.SetConcurrency(gzChunk, Threads) }

// Close fecha o último bloco (e encerra a goroutine do hash do bloco seguinte, que não vai existir).
func (b *blockGz) Close() error {
	err := b.cut()
	b.h.Sum()
	return err
}

// SetBlockTargetForTest muda o tamanho alvo dos blocos (só para testes de outros pacotes) e devolve o anterior.
func SetBlockTargetForTest(n int64) int64 {
	old := blockTarget
	blockTarget = n
	return old
}
