package cloud

import (
	"crypto/md5"  //nolint:gosec // o Google Drive expõe md5Checksum; usado só para conferir envio
	"crypto/sha1" //nolint:gosec // o OneDrive pessoal expõe sha1Hash; usado só para conferir envio
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"io"
	"sync"
)

// QuickXor implementa o QuickXorHash da Microsoft (hash de 160 bits usado pelo OneDrive for Business).
// Cada byte é combinado por XOR numa posição que avança 11 bits por byte, de forma circular em 160 bits; no fim o
// tamanho do arquivo (64 bits, little-endian) é combinado nos últimos 8 bytes.
//
// Como a posição volta ao começo a cada 160 bytes (160 × 11 bits = 11 voltas completas), o byte k cai sempre na mesma
// posição que o byte k+160. Então os bytes são primeiro somados por XOR na posição do ciclo (em palavras de 64 bits,
// 20 por ciclo) e só no Sum espalhados nos 160 bits: o resultado é o mesmo, dezenas de vezes mais rápido (0.0.48).
type QuickXor struct {
	acc    [160]byte // XOR dos bytes de cada posição do ciclo de 160 bytes
	length uint64
}

func NewQuickXor() *QuickXor { return &QuickXor{} }

func (q *QuickXor) Reset()         { *q = QuickXor{} }
func (q *QuickXor) Size() int      { return 20 }
func (q *QuickXor) BlockSize() int { return 64 }

func (q *QuickXor) Write(p []byte) (int, error) {
	total := len(p)
	k := int(q.length % 160)
	for k != 0 && len(p) > 0 { // até o começo de um ciclo
		q.acc[k] ^= p[0]
		p = p[1:]
		if k++; k == 160 {
			k = 0
		}
	}
	if len(p) >= 160 {
		var w [20]uint64
		for ; len(p) >= 160; p = p[160:] {
			for j := range w {
				w[j] ^= binary.LittleEndian.Uint64(p[8*j:])
			}
		}
		for j := range w {
			binary.LittleEndian.PutUint64(q.acc[8*j:], binary.LittleEndian.Uint64(q.acc[8*j:])^w[j])
		}
	}
	for i, b := range p { // resto (k é 0 aqui, se sobrou algo)
		q.acc[k+i] ^= b
	}
	q.length += uint64(total)
	return total, nil
}

func (q *QuickXor) Sum(b []byte) []byte {
	var out [20]byte
	for k, v := range q.acc {
		if v == 0 {
			continue
		}
		pos := 11 * k % 160
		idx, off := pos>>3, uint(pos&7)
		w := uint16(v) << off
		out[idx] ^= byte(w)
		out[(idx+1)%20] ^= byte(w >> 8)
	}
	var l [8]byte
	binary.LittleEndian.PutUint64(l[:], q.length)
	for i := 0; i < 8; i++ {
		out[12+i] ^= l[i]
	}
	return append(b, out[:]...)
}

var _ hash.Hash = (*QuickXor)(nil)

// Sums reúne todos os hashes calculados numa única leitura do arquivo.
type Sums struct {
	size                  int64
	sha256, sha1, md5, qx hash.Hash
	dbx                   *DropboxHash
}

func NewSums() *Sums {
	return &Sums{sha256: sha256.New(), sha1: sha1.New(), md5: md5.New(), qx: NewQuickXor(), dbx: NewDropboxHash()} //nolint:gosec
}

// Write calcula os cinco hashes; em trechos grandes, cada um numa goroutine (0.0.48: o envio não espera mais uma
// releitura inteira do arquivo só para os hashes).
func (s *Sums) Write(p []byte) (int, error) {
	s.size += int64(len(p))
	ws := []io.Writer{s.sha256, s.sha1, s.md5, s.qx, s.dbx}
	if len(p) < 256<<10 {
		for _, w := range ws {
			_, _ = w.Write(p)
		}
		return len(p), nil
	}
	var wg sync.WaitGroup
	for _, w := range ws {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = w.Write(p)
		}()
	}
	wg.Wait()
	return len(p), nil
}

type Digest struct {
	Size     int64
	SHA256   string // hex
	SHA1     string // hex
	MD5      string // hex
	QuickXor string // base64 (formato do OneDrive)
	Dropbox  string // hex (content_hash do Dropbox)
}

func (s *Sums) Digest() Digest {
	return Digest{Size: s.size, SHA256: hex.EncodeToString(s.sha256.Sum(nil)), SHA1: hex.EncodeToString(s.sha1.Sum(nil)),
		MD5: hex.EncodeToString(s.md5.Sum(nil)), QuickXor: base64.StdEncoding.EncodeToString(s.qx.Sum(nil)), Dropbox: s.dbx.Hex()}
}
