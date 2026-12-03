package cloud

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"hash"
	"testing"
)

func BenchmarkHashes(b *testing.B) {
	buf := make([]byte, 64<<20)
	_, _ = rand.Read(buf)
	for _, c := range []struct {
		n string
		h func() hash.Hash
	}{{"sha256", sha256.New}, {"sha1", sha1.New}, {"md5", md5.New}, {"quickxor", func() hash.Hash { return NewQuickXor() }}, {"dropbox", func() hash.Hash { return dbxHash{NewDropboxHash()} }}, {"sums", func() hash.Hash { return sumsHash{NewSums()} }}} {
		b.Run(c.n, func(b *testing.B) {
			h := c.h()
			b.SetBytes(int64(len(buf)))
			for i := 0; i < b.N; i++ {
				h.Write(buf)
			}
		})
	}
}

type sumsHash struct{ *Sums }

func (sumsHash) Sum(b []byte) []byte { return b }
func (sumsHash) Reset()              {}
func (sumsHash) Size() int           { return 0 }
func (sumsHash) BlockSize() int      { return 1 }

type dbxHash struct{ *DropboxHash }

func (dbxHash) Sum(b []byte) []byte { return b }
func (dbxHash) Reset()              {}
func (dbxHash) Size() int           { return 0 }
func (dbxHash) BlockSize() int      { return 1 }
