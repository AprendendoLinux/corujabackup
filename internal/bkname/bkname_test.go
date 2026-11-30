package bkname

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func files(names ...string) []File {
	var o []File
	for _, n := range names {
		o = append(o, File{Name: n})
	}
	return o
}

func names(fs []File) string {
	var s []string
	for _, f := range fs {
		s = append(s, f.Name)
	}
	return strings.Join(s, ",")
}

func TestParseENome(t *testing.T) {
	at := time.Date(2026, 11, 27, 3, 4, 5, 0, time.UTC)
	if n := Name("web", at, true); n != "web-20261127-030405-inc.tar.gz" || !Any.MatchString(n) {
		t.Fatal(n)
	}
	if s, inc, ok := Parse("web-20261127-030405-inc.tar.gz", "web"); !ok || !inc || s != "20261127-030405" {
		t.Fatal(s, inc, ok)
	}
	if _, inc, ok := Parse("web-20261127-030405.tar.gz", "web"); !ok || inc {
		t.Fatal("full")
	}
	for _, bad := range []string{"web-app-20261127-030405.tar.gz", "web-20261127-030405-inc.tar", "web-2026.tar.gz", "outro-20261127-030405.tar.gz"} {
		if _, _, ok := Parse(bad, "web"); ok {
			t.Errorf("%s não é do job web", bad)
		}
	}
}

func TestCadeiasERetencao(t *testing.T) {
	fs := files(
		"j-20261101-000000-inc.tar.gz", // incremental órfão (o full dele foi apagado)
		"j-20261102-000000.tar.gz", "j-20261103-000000-inc.tar.gz", "j-20261104-000000-inc.tar.gz",
		"j-20261109-000000.tar.gz", "j-20261110-000000-inc.tar.gz",
		"j-20261116-000000.tar.gz",
		"outro-20261101-000000.tar.gz", "leia-me.txt")
	ch := Chains(fs, "j")
	if len(ch) != 4 || len(ch[0]) != 1 || len(ch[1]) != 3 || len(ch[2]) != 2 || len(ch[3]) != 1 {
		t.Fatalf("cadeias: %v", ch)
	}
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	// manter 2 cadeias: apaga a de 09/11? não: mantém 16/11 e 09/11, apaga 02/11 (inteira) e o órfão
	if got := names(Retention(fs, "j", 2, 0, now)); got != "j-20261104-000000-inc.tar.gz,j-20261103-000000-inc.tar.gz,j-20261102-000000.tar.gz,j-20261101-000000-inc.tar.gz" {
		t.Fatalf("por cadeias: %s", got)
	}
	// por dias: só cai a cadeia cujo arquivo mais NOVO passou do prazo (a de 09/11 termina em 10/11: 6 dias)
	if got := names(Retention(fs, "j", 0, 7, now)); got != "j-20261104-000000-inc.tar.gz,j-20261103-000000-inc.tar.gz,j-20261102-000000.tar.gz,j-20261101-000000-inc.tar.gz" {
		t.Fatalf("por dias: %s", got)
	}
	// a cadeia em andamento (a mais nova) nunca cai, mesmo velha
	if got := names(Retention(files("j-20200101-000000.tar.gz", "j-20200102-000000-inc.tar.gz"), "j", 0, 1, now)); got != "" {
		t.Fatalf("a cadeia mais nova deve ficar inteira: %s", got)
	}
	if got := ChainUpTo(fs, "j", "j-20261104-000000-inc.tar.gz"); strings.Join(got, ",") != "j-20261102-000000.tar.gz,j-20261103-000000-inc.tar.gz,j-20261104-000000-inc.tar.gz" {
		t.Fatalf("cadeia até o incremental: %v", got)
	}
	if got := ChainUpTo(fs, "j", "j-20261116-000000.tar.gz"); len(got) != 1 {
		t.Fatalf("um full basta sozinho: %v", got)
	}
}

// Full manual (-manual): para a restauração abre uma cadeia; para a retenção entra na semana do full agendado anterior,
// e a semana só sai inteira (nenhum incremental fica sem o seu full).
func TestFullManual(t *testing.T) {
	when := time.Date(2026, 11, 25, 15, 0, 0, 0, time.UTC)
	if n := NameKind("web", when, KindManual); n != "web-20261125-150000-manual.tar.gz" || !Any.MatchString(n) {
		t.Fatalf("nome: %s", n)
	}
	if s, k, ok := ParseKind("web-20261125-150000-manual.tar.gz", "web"); !ok || k != KindManual || s != "20261125-150000" {
		t.Fatalf("parse: %s %s %v", s, k, ok)
	}
	if _, inc, _ := Parse("web-20261125-150000-manual.tar.gz", "web"); inc {
		t.Fatal("full manual não é incremental")
	}
	if IsDir("web-20261125-150000-manual.tar.gz") || !IsDir("web-20261125-150000") {
		t.Fatal("IsDir")
	}
	fs := files(
		"web-20261122-030000.tar.gz", "web-20261123-030000-inc.tar.gz", // semana 1: full de domingo
		"web-20261125-150000-manual.tar.gz", "web-20261126-030000-inc.tar.gz", // full manual na quarta + incremental
		"web-20261129-030000.tar.gz", "web-20261130-030000-inc.tar.gz", // semana 2
		"web-20261206-030000.tar.gz", // semana 3
	)
	// restauração: o incremental de quinta depende só do full manual
	if c := ChainUpTo(fs, "web", "web-20261126-030000-inc.tar.gz"); strings.Join(c, ",") != "web-20261125-150000-manual.tar.gz,web-20261126-030000-inc.tar.gz" {
		t.Fatalf("cadeia de restauração: %v", c)
	}
	if n := len(Chains(fs, "web")); n != 4 {
		t.Fatalf("cadeias de restauração: %d", n)
	}
	// retenção (manter 2 semanas): a semana 1 sai inteira, com o full manual e o incremental dele
	del := names(Retention(fs, "web", 2, 0, time.Time{}))
	if del != "web-20261126-030000-inc.tar.gz,web-20261125-150000-manual.tar.gz,web-20261123-030000-inc.tar.gz,web-20261122-030000.tar.gz" {
		t.Fatalf("retenção: %s", del)
	}
	// manter 3 semanas: nada sai (o full manual não conta como semana)
	if d := Retention(fs, "web", 3, 0, time.Time{}); len(d) != 0 {
		t.Fatalf("o full manual não deveria contar como semana: %v", d)
	}
	// um full manual sem nenhum agendado antes abre o grupo
	if d := Retention(files("web-20261125-150000-manual.tar.gz", "web-20261129-030000.tar.gz"), "web", 1, 0, time.Time{}); names(d) != "web-20261125-150000-manual.tar.gz" {
		t.Fatalf("manual sozinho: %v", names(d))
	}
}

// Formato novo (0.0.36): <agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs, com _inc/_manual.
func TestNomeNovo(t *testing.T) {
	at := time.Date(2026, 11, 28, 17, 30, 5, 0, time.UTC)
	p := Prefix("ClubeNaval337", "Site do Clube")
	if p != "clubenaval337_site-do-clube" {
		t.Fatal(p)
	}
	for kind, want := range map[string]string{
		KindFull:   "clubenaval337_site-do-clube_2026-11-28_17h-30m-05s.tar.gz",
		KindInc:    "clubenaval337_site-do-clube_2026-11-28_17h-30m-05s_inc.tar.gz",
		KindManual: "clubenaval337_site-do-clube_2026-11-28_17h-30m-05s_manual.tar.gz",
	} {
		n := NameKind(p, at, kind)
		if n != want || !Any.MatchString(n) {
			t.Fatalf("%s: %s", kind, n)
		}
		if s, k, ok := ParseKind(n, p); !ok || k != kind || s != "20261128-173005" {
			t.Fatalf("%s: %s %s %v", n, s, k, ok)
		}
		if pp, ok := PrefixOf(n); !ok || pp != p {
			t.Fatalf("PrefixOf(%s) = %s", n, pp)
		}
	}
	if d := DirName(p, at); d != "clubenaval337_site-do-clube_2026-11-28_17h-30m-05s" || !IsDir(d) {
		t.Fatal(d)
	}
	// o prefixo novo também reconhece os nomes antigos do mesmo job, e nenhum de outro job ou agente
	if _, k, ok := ParseKind("site-do-clube-20261101-000000-inc.tar.gz", p); !ok || k != KindInc {
		t.Fatal("nome antigo do mesmo job")
	}
	for _, bad := range []string{
		"outro_site-do-clube_2026-11-28_17h-30m-05s.tar.gz",           // outro agente
		"clubenaval337_site-do-clube-2_2026-11-28_17h-30m-05s.tar.gz", // outro job
		"clubenaval337_site_2026-11-28_17h-30m-05s.tar.gz",            // outro job (prefixo menor)
		"clubenaval337_site-do-clube_2026-11-28_17h-30m.tar.gz",       // carimbo incompleto
		"clubenaval337_site-do-clube_2026-13-28_17h-30m-05s.tar.gz",   // data impossível
		"site-do-clube-x-20261101-000000.tar.gz",                      // outro job (antigo)
	} {
		if _, _, ok := ParseKind(bad, p); ok {
			t.Errorf("%s não é do job", bad)
		}
	}
	// prefixo antigo (Server antigo) continua gerando e lendo o formato antigo
	if n := NameKind("site", at, KindInc); n != "site-20261128-173005-inc.tar.gz" {
		t.Fatal(n)
	}
	if pp, ok := PrefixOf("site-20261128-173005-inc.tar.gz"); !ok || pp != "site" {
		t.Fatal(pp)
	}
	if len(Taken(p, at)) != 4 {
		t.Fatal("Taken")
	}
}

// Atualização: o full ficou no nome antigo e os incrementais seguintes já saem no novo. A cadeia é uma só e a retenção
// trata os dois formatos juntos (sem cortar a cadeia).
func TestCadeiaAtravessaAAtualizacao(t *testing.T) {
	p := "srv_site"
	fs := files(
		"site-20261101-030000.tar.gz",
		"site-20261102-030000-inc.tar.gz",
		"srv_site_2026-11-03_03h-00m-00s_inc.tar.gz",
		"srv_site_2026-11-08_03h-00m-00s.tar.gz",
		"srv_site_2026-11-09_03h-00m-00s_inc.tar.gz",
		"outro_site_2026-11-09_03h-00m-00s.tar.gz", // outro agente na mesma pasta: nunca entra
	)
	ch := Chains(fs, p)
	if len(ch) != 2 || names(ch[0]) != "site-20261101-030000.tar.gz,site-20261102-030000-inc.tar.gz,srv_site_2026-11-03_03h-00m-00s_inc.tar.gz" {
		t.Fatalf("%d cadeias: %v", len(ch), ch)
	}
	if got := ChainUpTo(fs, p, "srv_site_2026-11-03_03h-00m-00s_inc.tar.gz"); len(got) != 3 || got[0] != "site-20261101-030000.tar.gz" {
		t.Fatal(got)
	}
	del := Retention(fs, p, 1, 0, time.Time{})
	if names(del) != "srv_site_2026-11-03_03h-00m-00s_inc.tar.gz,site-20261102-030000-inc.tar.gz,site-20261101-030000.tar.gz" {
		t.Fatal(names(del))
	}
	re := regexp.MustCompile(`^` + Pattern(p) + `$`)
	for _, n := range []string{"site-20261101-030000.tar.gz", "srv_site_2026-11-03_03h-00m-00s_inc.tar.gz", "srv_site_2026-11-03_03h-00m-00s"} {
		if !re.MatchString(n) {
			t.Errorf("Pattern deveria reconhecer %s", n)
		}
	}
	if re.MatchString("outro_site_2026-11-09_03h-00m-00s.tar.gz") {
		t.Error("Pattern não pode reconhecer outro agente")
	}
}
