package agentcore

// Hash em paralelo com a gravação (0.0.48): o SHA-256 do arquivo e o de cada bloco eram calculados um depois do outro,
// na mesma goroutine que grava, e limitavam a compactação de dados que não comprimem (vídeos, arquivos já compactados)
// à velocidade de dois SHA-256 seguidos. Agora cada um roda na sua goroutine, sobre uma cópia dos bytes gravados.

import (
	"crypto/sha256"
	"hash"
	"sync"
)

type asyncHash struct {
	h    hash.Hash
	ch   chan []byte
	done chan struct{}
	once sync.Once
	sum  []byte
}

var hashBufs = sync.Pool{New: func() any { return make([]byte, 0, 1<<20) }}

func newAsyncHash() *asyncHash {
	a := &asyncHash{h: sha256.New(), ch: make(chan []byte, 16), done: make(chan struct{})}
	go func() {
		defer close(a.done)
		for b := range a.ch {
			a.h.Write(b)
			if cap(b) == 1<<20 {
				hashBufs.Put(b[:0]) //nolint:staticcheck // fatias reaproveitadas
			}
		}
	}()
	return a
}

func (a *asyncHash) Write(p []byte) (int, error) {
	var b []byte
	if len(p) <= 1<<20 {
		b = append(hashBufs.Get().([]byte), p...)
	} else {
		b = append([]byte(nil), p...)
	}
	a.ch <- b
	return len(p), nil
}

// Sum espera o que falta e devolve o resumo (depois dele, o hash não aceita mais bytes).
func (a *asyncHash) Sum() []byte {
	a.once.Do(func() {
		close(a.ch)
		<-a.done
		a.sum = a.h.Sum(nil)
	})
	return a.sum
}
