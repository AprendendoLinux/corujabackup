package agentcore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type logCap struct{ lines []string }

func (l *logCap) hooks() Hooks {
	return Hooks{Logf: func(level, f string, a ...any) { l.lines = append(l.lines, level+": "+fmt.Sprintf(f, a...)) }}
}

// O índice de busca do Dovecot (fts-flatcurve) apaga arquivos entre a listagem e a cópia: antes saía "sem permissão
// para ler … no such file or directory" como aviso; agora é informação, com o resumo e a sugestão de exclusão.
func TestArquivoApagadoDuranteOBackupNaoEAviso(t *testing.T) {
	var l logCap
	h := l.hooks().trackGone()
	dir := t.TempDir()
	_, errGone := os.Open(filepath.Join(dir, "sumiu.glass"))
	if !errors.Is(errGone, fs.ErrNotExist) {
		t.Fatalf("esperava ErrNotExist, veio %v", errGone)
	}
	base := "/srv/mailcow-dockerized/data/vmail-index-vol-1/m@x.com.br/.Sent/fts-flatcurve/index.7873/"
	if h.readFailed(base+"postlist.glass", errGone) || h.readFailed(base+"termlist.glass", errGone) {
		t.Fatal("arquivo apagado durante o backup não pode contar como aviso")
	}
	if !h.readFailed("/etc/shadow", &fs.PathError{Op: "open", Path: "/etc/shadow", Err: fs.ErrPermission}) {
		t.Fatal("falta de permissão continua sendo aviso")
	}
	if !h.readFailed("/srv/x", errors.New("input/output error")) {
		t.Fatal("outro erro continua sendo aviso")
	}
	h.logGone()
	all := strings.Join(l.lines, "\n")
	for _, want := range []string{
		"info: apagado durante o backup (existia na listagem, mas não na hora da cópia; não é erro): " + base + "postlist.glass",
		"warn: sem permissão para ler /etc/shadow",
		"warn: não foi possível ler /srv/x: input/output error",
		"info: 2 arquivo(s) foram apagados pelo próprio sistema",
		`exclua do job o padrão "fts-flatcurve/"`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("faltou no log %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "sem permissão para ler "+base) {
		t.Errorf("arquivo apagado ainda aparece como falta de permissão:\n%s", all)
	}
}

func TestArquivosApagadosEmMassaResumidos(t *testing.T) {
	var l logCap
	h := l.hooks().trackGone()
	for i := range goneShown + 5 {
		h.vanished(fmt.Sprintf("/var/app/sessions/s%d", i), fs.ErrNotExist)
	}
	h.logGone()
	if got := len(l.lines); got != goneShown+1 {
		t.Fatalf("esperava %d linhas (uma por arquivo até o limite + o resumo), vieram %d", goneShown+1, got)
	}
	last := l.lines[len(l.lines)-1]
	if !strings.Contains(last, fmt.Sprintf("%d arquivo(s)", goneShown+5)) || !strings.Contains(last, `"/var/app/sessions/"`) {
		t.Fatalf("resumo inesperado: %s", last)
	}
}

func TestSemArquivosApagadosSemResumo(t *testing.T) {
	var l logCap
	h := l.hooks().trackGone()
	h.logGone()
	Hooks{}.logGone()
	if len(l.lines) != 0 {
		t.Fatalf("não devia logar nada: %v", l.lines)
	}
}

func TestSugestaoDeExclusao(t *testing.T) {
	for in, want := range map[string]string{
		"/home/u/.cache/mozilla/x":         ".cache/",
		"/srv/app/tmp/upload/a":            "tmp/",
		"/srv/app/data/a.db-journal":       "/srv/app/data/",
		"/a":                               "/a",
		"/srv/m/Fts-Flatcurve/index.1/x.g": "Fts-Flatcurve/",
	} {
		if got := excludeHint(in); got != want {
			t.Errorf("excludeHint(%q) = %q, esperava %q", in, got, want)
		}
	}
	ex := NewExcluder([]string{"fts-flatcurve/"})
	if !ex.MatchEntry("/srv/m/.Sent/fts-flatcurve", true) {
		t.Error("o padrão sugerido não exclui a pasta")
	}
}
