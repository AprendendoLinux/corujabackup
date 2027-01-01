package agentcore

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
)

// goneShown é quantos arquivos apagados durante o backup aparecem um a um no log; os demais só entram no resumo.
const goneShown = 20

// goneFiles junta os itens que existiam na listagem das pastas, mas foram apagados antes da cópia (índices de busca,
// caches e temporários que o próprio sistema recria o tempo todo). Não é aviso: nada se perdeu, eles só não existem mais
// (0.1.0; antes, saíam como "sem permissão para ler").
type goneFiles struct {
	mu   sync.Mutex
	n    int
	dirs map[string]int // onde sugerir a exclusão → quantos sumiram ali
}

// trackGone prepara o registro dos arquivos apagados durante o backup (uma vez por execução).
func (h Hooks) trackGone() Hooks {
	if h.gone == nil {
		h.gone = &goneFiles{dirs: map[string]int{}}
	}
	return h
}

// vanished diz se err é de um item apagado durante o backup; nesse caso ele fica registrado (linha informativa e
// resumo no fim), sem contar como aviso.
func (h Hooks) vanished(logical string, err error) bool {
	if !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	n := 1
	if g := h.gone; g != nil {
		g.mu.Lock()
		g.n++
		n = g.n
		g.dirs[excludeHint(logical)]++
		g.mu.Unlock()
	}
	if n <= goneShown {
		h.log("info", "apagado durante o backup (existia na listagem, mas não na hora da cópia; não é erro): %s", ShowPath(logical))
	}
	return true
}

// readFailed registra a falha ao abrir ou ler um arquivo da origem e diz se ela conta como aviso.
func (h Hooks) readFailed(logical string, err error) bool {
	if h.vanished(logical, err) {
		return false
	}
	if errors.Is(err, fs.ErrPermission) {
		h.log("warn", "sem permissão para ler %s: %v", ShowPath(logical), err)
	} else {
		h.log("warn", "não foi possível ler %s: %v", ShowPath(logical), err)
	}
	return true
}

// logGone resume, no fim da execução, os arquivos apagados durante o backup e sugere o que excluir do job.
func (h Hooks) logGone() {
	g := h.gone
	if g == nil {
		return
	}
	g.mu.Lock()
	n := g.n
	type dn struct {
		d string
		n int
	}
	var ds []dn
	for d, c := range g.dirs {
		ds = append(ds, dn{d, c})
	}
	g.mu.Unlock()
	if n == 0 {
		return
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].n > ds[j].n || ds[i].n == ds[j].n && ds[i].d < ds[j].d })
	more := ""
	if n > goneShown {
		more = fmt.Sprintf(" (só os primeiros %d aparecem acima)", goneShown)
	}
	h.log("info", "%d arquivo(s) foram apagados pelo próprio sistema entre a listagem das pastas e a cópia%s: não é erro, eles não existiam mais e o resto foi salvo normalmente. Isso é comum em índices de busca, caches e arquivos temporários, que mudam o tempo todo; se acontecer sempre, exclua do job o padrão \"%s\"",
		n, more, ds[0].d)
}

// volatileDirs são nomes de pastas que guardam só dados que o próprio programa recria (índices de busca, caches e
// temporários): quando algo some dentro delas, a sugestão é excluí-las pelo nome, em qualquer lugar.
var volatileDirs = map[string]bool{
	"fts-flatcurve": true, "xapian-indexes": true, "lucene-indexes": true, "fts-solr": true,
	"cache": true, ".cache": true, "caches": true, "tmp": true, ".tmp": true, "temp": true,
}

// excludeHint devolve o padrão de exclusão (sintaxe do Excluder) sugerido para um item apagado durante o backup: a pasta
// volátil conhecida mais próxima da raiz ("fts-flatcurve/") ou, sem ela, a pasta onde ele estava ("/srv/app/x/").
func excludeHint(logical string) string {
	p := strings.ReplaceAll(logical, "\\", "/")
	parts := strings.Split(p, "/")
	for _, s := range parts[:len(parts)-1] {
		if volatileDirs[strings.ToLower(s)] {
			return s + "/"
		}
	}
	d := path.Dir(p)
	if d == "/" || d == "." {
		return p
	}
	return d + "/"
}
