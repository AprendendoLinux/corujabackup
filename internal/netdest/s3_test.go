package netdest

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Vetores da documentação da AWS (Signature Version 4, exemplos do S3): mesma chave, data e assinatura esperada.
func TestS3AssinaturaVetoresAWS(t *testing.T) {
	c := Config{Type: TypeS3, Bucket: "examplebucket", Region: "us-east-1", User: "AKIAIOSFODNN7EXAMPLE", Password: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	conn, _ := dialS3(context.Background(), c)
	s := conn.(*s3Conn)
	s.now = func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) }
	if s.host != "examplebucket.s3.us-east-1.amazonaws.com" {
		t.Fatalf("endereço: %s", s.host)
	}
	s.host = "examplebucket.s3.amazonaws.com" // os exemplos usam o endereço global
	cases := []struct{ query, sig string }{
		{"lifecycle", "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"},
		{"max-keys=2&prefix=J", "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest("GET", "https://"+s.host+"/?"+tc.query, nil)
		s.sign(req, s3EmptySHA)
		a := req.Header.Get("Authorization")
		if !strings.HasSuffix(a, "Signature="+tc.sig) || !strings.Contains(a, "SignedHeaders=host;x-amz-content-sha256;x-amz-date") {
			t.Errorf("%s: %s", tc.query, a)
		}
	}
}

func TestS3Configuracao(t *testing.T) {
	ok := Config{Type: TypeS3, Bucket: "demo-bucket", Region: "us-east-1", User: "AKIA123", Password: "x"}
	if err := ok.Normalize(); err != nil || ok.Verify != VerifyParts {
		t.Fatalf("válida: %v %+v", err, ok)
	}
	bad := []Config{
		{Type: TypeS3, Bucket: "Bucket_Errado", Region: "us-east-1", User: "a", Password: "b"},
		{Type: TypeS3, Bucket: "demo", Region: "us-east-1", User: "a", Password: ""},
		{Type: TypeS3, Bucket: "demo", Region: "us-east-1", User: "a", Password: "b", StorageClass: "DEEP_ARCHIVE"},
		{Type: TypeS3, Bucket: "demo", Region: "us-east-1", User: "a", Password: "b", Host: "https://x/y"},
	}
	for i, c := range bad {
		if err := c.Normalize(); err == nil {
			t.Errorf("caso %d deveria falhar", i)
		}
	}
	// compatível: endereço com protocolo é limpo; sem região vale us-east-1; MinIO fica em path-style
	m := Config{Type: TypeS3, Host: "http://minio.local", Port: 9000, Bucket: "backups", User: "a", Password: "b", TLS: TLSNone}
	if err := m.Normalize(); err != nil || m.Host != "minio.local" || m.Region != "us-east-1" {
		t.Fatalf("minio: %v %+v", err, m)
	}
	conn, _ := dialS3(context.Background(), m)
	if s := conn.(*s3Conn); s.host != "minio.local:9000" || !s.path || s.scheme != "http" || s.objectPath("a b/ç.tar.gz") != "/backups/a%20b/%C3%A7.tar.gz" {
		t.Fatalf("minio: %+v %s", s, s.objectPath("a b/ç.tar.gz"))
	}
	// bucket com ponto na AWS usa path-style (o certificado *.s3 não cobre o ponto)
	d := Config{Type: TypeS3, Bucket: "meu.bucket", Region: "sa-east-1", User: "a", Password: "b"}
	_ = d.Normalize()
	conn, _ = dialS3(context.Background(), d)
	if s := conn.(*s3Conn); s.host != "s3.sa-east-1.amazonaws.com" || !s.path {
		t.Fatalf("bucket com ponto: %+v", s)
	}
	// o bucket é o "local" do job (como o compartilhamento do SMB): um storage, vários buckets
	e, a, l := ok.Split()
	if e.User != "" || e.Password != "" || a.User != "AKIA123" || e.Bucket != "" || l.Share != "demo-bucket" {
		t.Fatalf("split: %+v %+v %+v", e, a, l)
	}
	if err := e.NormalizeNoLocation(); err != nil {
		t.Fatalf("storage sem bucket: %v", err)
	}
	if j := Join(e, a, Location{Share: "outro-bucket", Base: "coruja"}); j.Bucket != "outro-bucket" || j.User != "AKIA123" || j.BasePath != "coruja" {
		t.Fatalf("join: %+v", j)
	}
	if s := (Access{User: "AKIATIP3SHGBX6TGDRXG"}).Summary(TypeS3); s != "AKIA…DRXG" {
		t.Fatalf("resumo: %s", s)
	}
}

func TestS3MensagensDeErro(t *testing.T) {
	for code, want := range map[string]string{"InvalidAccessKeyId": "Access Key ID", "SignatureDoesNotMatch": "Secret", "NoSuchBucket": "bucket não existe", "RequestTimeTooSkewed": "relógio"} {
		if m := (&s3Error{Status: 403, Code: code}).Error(); !strings.Contains(m, want) {
			t.Errorf("%s: %s", code, m)
		}
	}
	if m := (&s3Error{Status: 403, Code: "AccessDenied", Op: s3Op("PUT", "a/b", nil, "demo")}).Error(); !strings.Contains(m, "s3:PutObject") || !strings.Contains(m, "demo") {
		t.Errorf("acesso negado com a operação: %s", m)
	}
	if m := (&s3Error{Status: 403, Code: "AccessDenied", Op: s3Op("GET", "", nil, "demo")}).Error(); !strings.Contains(m, "s3:ListBucket") {
		t.Errorf("listar: %s", m)
	}
	if m := (&s3Error{Status: 400, Code: "AuthorizationHeaderMalformed", Region: "us-east-1"}).Error(); !strings.Contains(m, "us-east-1") {
		t.Errorf("região: %s", m)
	}
}
