package netdest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestS3Real fala com um S3 de verdade (MinIO em contêiner ou a própria AWS). Só roda com
// CORUJA_TEST_S3="host|porta|bucket|chave|segredo|http" (host vazio = AWS; o último campo "http" = sem TLS) e
// CORUJA_TEST_S3_REGION (padrão us-east-1).
func TestS3Real(t *testing.T) {
	env := os.Getenv("CORUJA_TEST_S3")
	if env == "" {
		t.Skip("defina CORUJA_TEST_S3 para testar contra um S3 de verdade")
	}
	f := strings.Split(env, "|")
	if len(f) != 6 {
		t.Fatal("CORUJA_TEST_S3 = host|porta|bucket|chave|segredo|http")
	}
	port := 0
	if f[1] != "" {
		port = atoi(f[1])
	}
	c := Config{Type: TypeS3, Host: f[0], Port: port, Bucket: f[2], User: f[3], Password: f[4], Region: os.Getenv("CORUJA_TEST_S3_REGION"),
		BasePath: "coruja-teste-" + time.Now().Format("150405")}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if f[5] == "http" {
		c.TLS = TLSNone
	}
	ctx := context.Background()
	t.Cleanup(func() {
		if conn, _, err := Dial(ctx, c, Env{}); err == nil {
			_ = conn.RemoveAll("")
		}
	})

	if r, err := TestAccess(ctx, c, Env{}); err != nil || !strings.Contains(r.Detail, "chave aceita") {
		t.Fatalf("teste do acesso: %v %+v", err, r)
	}
	noBucket := c
	noBucket.Bucket = ""
	if r, err := TestAccess(ctx, noBucket, Env{}); err != nil || !slices.Contains(r.Shares, c.Bucket) {
		t.Fatalf("lista de buckets: %v %+v", err, r)
	} else {
		t.Log(r.Detail, r.Shares)
	}
	if r, err := Test(ctx, c, Env{}); err != nil {
		t.Fatalf("teste do storage: %v", err)
	} else {
		t.Log(r.Detail)
	}

	// 40 MB: três partes (16 + 16 + 8), conferidas pelo serviço
	dir := t.TempDir()
	src := filepath.Join(dir, "backup.tar.gz")
	data := make([]byte, 40<<20+12345)
	_, _ = rand.Read(data)
	_ = os.WriteFile(src, data, 0o600)
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	var last int64
	res, err := Send(ctx, c, Env{}, Job{Folder: "job1", LocalPath: src, Name: "srv_job1_2026-12-01_10h-00m-00s.tar.gz", SHA256: want, Prefix: "srv_job1", Keep: 2, Now: time.Now(),
		Progress: func(stage string, sent, total int64) {
			if stage == StageUpload {
				last = sent
			}
		}})
	if err != nil {
		t.Fatalf("envio: %v", err)
	}
	if res.VerifiedBy != s3VerifiedBy || res.Hash != want || last != int64(len(data)) {
		t.Fatalf("resultado: %+v (enviado %d)", res, last)
	}
	conn, _, err := Dial(ctx, c, Env{})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := conn.List("job1")
	if len(files) != 1 || files[0].Size != int64(len(data)) || files[0].Name != "srv_job1_2026-12-01_10h-00m-00s.tar.gz" {
		t.Fatalf("lista (sem o temporário .coruja-part): %+v", files)
	}
	if dirs, _ := conn.Dirs(""); len(dirs) != 1 || dirs[0] != "job1" {
		t.Fatalf("pastas: %v", dirs)
	}
	// leitura de um trecho no meio (restauração seletiva)
	rc, err := OpenStream(ctx, c, Env{}, "job1", files[0].Name, 20<<20)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 4096)
	if _, err := io.ReadFull(rc, chunk); err != nil || !bytes.Equal(chunk, data[20<<20:20<<20+4096]) {
		t.Fatalf("trecho: %v", err)
	}
	rc.Close()
	// trazer o arquivo inteiro conferindo o SHA-256
	if n, err := Fetch(ctx, c, Env{}, "job1", files[0].Name, filepath.Join(dir, "trazido"), want); err != nil || n != int64(len(data)) {
		t.Fatalf("fetch: %d %v", n, err)
	}
	// conferência completa (relendo) também funciona
	full := c
	full.Verify = VerifyFull
	small := filepath.Join(dir, "p.tar.gz")
	_ = os.WriteFile(small, []byte("pequeno"), 0o600)
	ps := sha256.Sum256([]byte("pequeno"))
	if r, err := Send(ctx, full, Env{}, Job{Folder: "job1", LocalPath: small, Name: "srv_job1_2026-12-02_10h-00m-00s.tar.gz", SHA256: hex.EncodeToString(ps[:]), Prefix: "srv_job1", Keep: 1, Now: time.Now()}); err != nil || r.VerifiedBy != "sha256" {
		t.Fatalf("conferência completa: %v %+v", err, r)
	} else if len(r.Retention) != 1 {
		t.Fatalf("retenção (manter 1): %+v", r.Retention)
	}
	// link (formato pasta aberta) = cópia no serviço
	if err := conn.(Linker).Link("job1/srv_job1_2026-12-02_10h-00m-00s.tar.gz", "job2/copia.tar.gz"); err != nil {
		t.Fatalf("link: %v", err)
	}
	if n, err := conn.Size("job2", "copia.tar.gz"); err != nil || n != 7 {
		t.Fatalf("cópia: %d %v", n, err)
	}
	if err := conn.RemoveAll("job2"); err != nil {
		t.Fatal(err)
	}
	if f, _ := conn.List("job2"); len(f) != 0 {
		t.Fatalf("RemoveAll: %+v", f)
	}

	// erros explicados
	bad := c
	bad.Password = "segredo-errado"
	if _, err := TestAccess(ctx, bad, Env{}); err == nil || !strings.Contains(err.Error(), "Secret") {
		t.Fatalf("segredo errado: %v", err)
	}
	nob := c
	nob.Bucket = "nao-existe-" + time.Now().Format("150405")
	if _, err := TestAccess(ctx, nob, Env{}); err == nil || !strings.Contains(err.Error(), "bucket") {
		t.Fatalf("bucket inexistente: %v", err)
	}
}

func atoi(s string) int {
	n := 0
	for _, ch := range s {
		n = n*10 + int(ch-'0')
	}
	return n
}
