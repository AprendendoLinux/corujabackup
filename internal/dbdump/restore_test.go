package dbdump

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefinersDoDump(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "app.sql")
	// um DEFINER logo depois do primeiro bloco de 1 MiB (cai entre dois blocos de leitura), repetidos e com crase escapada
	big := strings.Repeat("x", 1<<20-20)
	dump := big + "/*!50013 DEFINER=`clubenaval12`@`%` SQL SECURITY DEFINER */\n" +
		"CREATE DEFINER=`clubenaval12`@`%` TRIGGER t1 ...\n" +
		"/*!50013 DEFINER=`root`@`localhost` */\n" +
		"CREATE DEFINER=`o``brien`@`10.0.0.%` PROCEDURE p() ...\n"
	if err := os.WriteFile(p, []byte(dump), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := definers(p)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"clubenaval12", "%"}, {"root", "localhost"}, {"o`brien", "10.0.0.%"}}
	if len(got) != len(want) {
		t.Fatalf("contas: %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("conta %d: %v, esperado %v", i, got[i], want[i])
		}
	}
	if s := sqlString(`o'b\r`); s != `'o''b\\r'` {
		t.Fatal(s)
	}
}

// O tempo do teste de restauração cresce com o tamanho dos dumps (0.0.96): 20 min fixos não davam para 3,6 GiB.
func TestTempoDoTesteDeRestauracao(t *testing.T) {
	gib := int64(1 << 30)
	out := func(bs ...int64) *Output {
		o := &Output{}
		for i, b := range bs {
			o.Files = append(o.Files, DumpFile{DB: fmt.Sprintf("b%d", i), Bytes: b})
		}
		o.Files = append(o.Files, DumpFile{Name: "globais.sql", Bytes: 50 * gib}) // globais não contam
		return o
	}
	for _, c := range []struct {
		o    *Output
		want time.Duration
		txt  string
	}{
		{out(), 20 * time.Minute, "20 min"},
		{out(gib), 35 * time.Minute, "35 min"},
		{out(gib*18/10, gib, gib*8/10), 74 * time.Minute, "1h14"},
		{out(100 * gib), 12 * time.Hour, "12h"},
	} {
		if got := restoreBudget(c.o); got != c.want || fmtMinutes(got) != c.txt {
			t.Errorf("%d bytes: %v (%s), esperado %v (%s)", dumpBytes(c.o), got, fmtMinutes(got), c.want, c.txt)
		}
	}
}

// Quando o tempo acaba, quem ficou de fora sai como não testado (e não como falha que "pode depender de outro banco"),
// e quem já falhou continua com o próprio erro.
func TestRestauracaoParaQuandoOTempoAcaba(t *testing.T) {
	var lines []string
	h := Hooks{Logf: func(level, f string, a ...any) { lines = append(lines, level+": "+fmt.Sprintf(f, a...)) }}
	dbs := []DumpFile{{DB: "a"}, {DB: "dep"}, {DB: "grande"}, {DB: "c"}, {DB: "d"}}
	parent := context.Background()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	try := func(f DumpFile, pass int) (int64, error) {
		switch f.DB {
		case "dep":
			return 0, errors.New("tabela de outro banco não existe")
		case "grande": // o tempo acaba no meio dele
			cancel()
			return 0, ctx.Err()
		}
		return 3, nil
	}
	restored, lastErr, untested, err := restoreAll(ctx, parent, dbs, len(dbs), h, try)
	if err != nil {
		t.Fatal(err)
	}
	if restored != 1 || len(lastErr) != 1 || lastErr["dep"] == nil || strings.Join(untested, ",") != "grande,c,d" {
		t.Fatalf("restaurados %d, erros %v, não testados %v\n%s", restored, lastErr, untested, strings.Join(lines, "\n"))
	}
	for _, l := range lines {
		if strings.Contains(l, "grande não restaurou agora") {
			t.Fatalf("o tempo esgotado não é falha a tentar de novo: %s", l)
		}
	}
	// o job cancelado (parent) continua sendo cancelamento
	p2, c2 := context.WithCancel(context.Background())
	c2()
	if _, _, _, err := restoreAll(p2, p2, dbs, len(dbs), h, try); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelado: %v", err)
	}
}
