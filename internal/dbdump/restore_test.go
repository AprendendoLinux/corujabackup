package dbdump

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
