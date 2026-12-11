package agentcore

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Achado o que se queria, a leitura para: o dump de um banco pequeno no começo de um backup de vários GiB não obriga a
// descompactar o arquivo inteiro (a restauração de um banco de 1 KiB levava mais de um minuto num backup de 3,5 GB).
func TestLeituraParaAoAcharOPedido(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bancos.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	add := func(name string, data []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add("bkp.sql.gz", []byte("CREATE TABLE x (id int);"))
	big := make([]byte, 8<<20) // aleatório: o gzip não o encolhe
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	add("grande.sql.gz", big)
	add("outro.sql.gz", []byte("ultimo"))
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	total := fileSize(p)

	var cr *countingReader
	wrap := func(r io.Reader) io.Reader { cr = &countingReader{r: r}; return cr }
	var got string
	err = eachMemberVia(context.Background(), p, wrap, func(rel string) bool { return rel == "bkp.sql.gz" }, func(_ *tar.Header, r io.Reader, _ string) error {
		b, err := io.ReadAll(r)
		got = string(b)
		if err != nil {
			return err
		}
		return errEnough
	})
	if err != nil {
		t.Fatalf("errEnough deve encerrar sem erro: %v", err)
	}
	if got != "CREATE TABLE x (id int);" {
		t.Fatalf("conteúdo lido: %q", got)
	}
	if cr.n > total/4 {
		t.Fatalf("leu %d de %d bytes: devia parar logo depois do primeiro item", cr.n, total)
	}

	// copyMember e o .zip de vários itens também param ao achar o que foi pedido
	if err := copyMember(context.Background(), p, "bkp.sql.gz", io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := copyMember(context.Background(), p, "nao-existe.sql.gz", io.Discard); err == nil {
		t.Fatal("item ausente deve dar erro")
	}
	if err := zipFlat(context.Background(), p, nil, func(rel string) bool { return rel == "bkp.sql.gz" || rel == "outro.sql.gz" }, 2, io.Discard); err != nil {
		t.Fatal(err)
	}
}
