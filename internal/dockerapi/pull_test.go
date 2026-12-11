package dockerapi

import (
	"strings"
	"testing"
)

func TestAndamentoDoDownloadDaImagem(t *testing.T) {
	stream := `{"status":"Pulling from library/mysql","id":"5.7"}
{"status":"Pulling fs layer","progressDetail":{},"id":"a"}
{"status":"Pulling fs layer","progressDetail":{},"id":"b"}
{"status":"Downloading","progressDetail":{"current":100,"total":1000},"id":"a"}
{"status":"Downloading","progressDetail":{"current":50,"total":200},"id":"b"}
{"status":"Download complete","progressDetail":{},"id":"b"}
{"status":"Downloading","progressDetail":{"current":1000,"total":1000},"id":"a"}
{"status":"Extracting","progressDetail":{"current":500,"total":1000},"id":"a"}
{"status":"Pull complete","progressDetail":{},"id":"a"}
{"status":"Extracting","progressDetail":{"current":200,"total":200},"id":"b"}
{"status":"Pull complete","progressDetail":{},"id":"b"}
{"status":"Digest: sha256:x"}
{"status":"Status: Downloaded newer image for mysql:5.7"}
`
	var seen [][2]int64
	if err := readPull(strings.NewReader(stream), "mysql:5.7", func(d, t int64) { seen = append(seen, [2]int64{d, t}) }); err != nil {
		t.Fatal(err)
	}
	last := seen[len(seen)-1]
	if last != [2]int64{2400, 2400} {
		t.Fatalf("no fim, tudo baixado e descompactado: %v", seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i][0]*seen[i-1][1] < seen[i-1][0]*seen[i][1] && seen[i][1] == seen[i-1][1] {
			t.Fatalf("o andamento não pode voltar: %v", seen)
		}
	}
	if seen[0] != [2]int64{100, 2000} {
		t.Fatalf("primeiro andamento: %v", seen[0])
	}
	err := readPull(strings.NewReader(`{"status":"Pulling fs layer","id":"a"}
{"error":"toomanyrequests: You have reached your pull rate limit"}`), "mysql:5.7", nil)
	if err == nil || !strings.Contains(err.Error(), "pull rate limit") {
		t.Fatalf("erro do registro: %v", err)
	}
}
