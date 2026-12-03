package agentcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
)

// filesMap copia o índice num mapa (só para os testes compararem com facilidade).
func filesMap(x *fileIndex) map[string]fileMeta {
	m := map[string]fileMeta{}
	x.Range(func(p string, v fileMeta) bool { m[p] = v; return true })
	return m
}

// legacySnapshot é o retrato como era gravado até a 0.0.48 (JSON com o mapa inteiro).
type legacySnapshot struct {
	Version  int                 `json:"version"`
	Sig      string              `json:"sig"`
	Chain    string              `json:"chain"`
	FullDay  string              `json:"full_day"`
	Last     string              `json:"last"`
	Archives []string            `json:"archives"`
	Files    map[string]fileMeta `json:"files"`
	Blocks   map[string][]Block  `json:"blocks,omitempty"`
}

// randomTree monta uma árvore com pastas, arquivos, links e a própria raiz, inserida fora de ordem.
func randomTree(r *rand.Rand, n int) map[string]fileMeta {
	m := map[string]fileMeta{"/": {Mode: uint32(fs.ModeDir | 0o755)}}
	for i := 0; i < n; i++ {
		depth := 1 + r.Intn(4)
		p := ""
		for d := 0; d < depth; d++ {
			p += fmt.Sprintf("/d%d", r.Intn(5))
			m[p] = fileMeta{Mode: uint32(fs.ModeDir | 0o750), MTime: int64(d), A: r.Intn(3), B: 1}
		}
		f := fileMeta{Size: r.Int63n(1 << 40), MTime: r.Int63(), CTime: -r.Int63n(1000), Ino: r.Uint64(), Dev: 2049, Mode: 0o640, A: r.Intn(3), B: r.Intn(9)}
		switch r.Intn(5) {
		case 0:
			f.Mode = uint32(fs.ModeSymlink | 0o777)
			f.L = "../alvo ç"
		case 1:
			f.H, f.U, f.G = fmt.Sprintf("%064x", r.Int63()), 1000, -1
		}
		m[p+fmt.Sprintf("/arq %d-é.txt", r.Intn(50))] = f
	}
	return m
}

func TestIndiceDoRetrato(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	want := randomTree(r, 3000)
	x := newFileIndex()
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	r.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	for _, k := range keys {
		x.Set(k, fileMeta{Size: 1}) // grava e depois substitui: continua um item só
		x.Set(k, want[k])
	}
	if x.Len() != len(want) || !reflect.DeepEqual(filesMap(x), want) {
		t.Fatalf("índice diferente do mapa: %d x %d itens", x.Len(), len(want))
	}
	for k, v := range want {
		if got, ok := x.Get(k); !ok || got != v {
			t.Fatalf("Get(%q) = %+v %v, esperado %+v", k, got, ok, v)
		}
	}
	for _, k := range []string{"/nao", "/d1/nao", "/d1/arq 999-é.txt", ""} {
		if _, ok := x.Get(k); ok && k != "" {
			t.Fatalf("Get(%q) achou um item que não existe", k)
		}
	}

	snap := &Snapshot{Version: snapshotVersion, Sig: "s", Chain: "c", FullDay: "2026-12-01", Last: "l", Archives: []string{"a", "b"},
		Blocks: map[string][]Block{"a": {{O: 0, E: 9, H: "h"}}}, Files: x}
	head := func(s *Snapshot) Snapshot { c := *s; c.Files = nil; return c }

	// formato novo: ida e volta
	var bin bytes.Buffer
	if err := writeSnapshot(&bin, snap); err != nil {
		t.Fatal(err)
	}
	got, err := readSnapshot(bytes.NewReader(bin.Bytes()))
	if err != nil || !reflect.DeepEqual(filesMap(got.Files), want) || !reflect.DeepEqual(head(got), head(snap)) {
		t.Fatalf("binário: %v", err)
	}
	// busca de um item em fluxo: igual ao Get, para todos os itens e para os que não existem
	look := append(append([]string{}, keys...), "/nao", "/d1/nao", "/d4/d4/d4/d4/zzz", "/a")
	for _, k := range look {
		m, ok, err := lookupSnapshot(bytes.NewReader(bin.Bytes()), k)
		wm, wok := x.Get(k)
		if err != nil || ok != wok || m != wm {
			t.Fatalf("lookupSnapshot(%q) = %+v %v %v, esperado %+v %v", k, m, ok, err, wm, wok)
		}
	}
	// formato antigo (JSON da 0.0.48) lido pelo agente novo
	old, _ := json.Marshal(legacySnapshot{Version: snapshotVersion, Sig: "s", Chain: "c", FullDay: "2026-12-01", Last: "l", Archives: []string{"a", "b"},
		Blocks: snap.Blocks, Files: want})
	if m, ok, err := lookupSnapshot(bytes.NewReader(old), keys[0]); err != nil || !ok || m != want[keys[0]] {
		t.Fatalf("lookupSnapshot no JSON antigo: %v %v", ok, err)
	}
	got, err = readSnapshot(bytes.NewReader(old))
	if err != nil || !reflect.DeepEqual(filesMap(got.Files), want) || !reflect.DeepEqual(head(got), head(snap)) {
		t.Fatalf("JSON antigo: %v", err)
	}
	// o JSON gravado em fluxo (catálogo dos backups em pasta) é lido pelos agentes antigos
	var js bytes.Buffer
	if err := writeSnapshotJSON(&js, snap); err != nil {
		t.Fatal(err)
	}
	var leg legacySnapshot
	if err := json.Unmarshal(js.Bytes(), &leg); err != nil || !reflect.DeepEqual(leg.Files, want) || leg.Last != "l" || len(leg.Blocks["a"]) != 1 {
		t.Fatalf("JSON em fluxo ilegível para o agente antigo: %v", err)
	}
	for _, bad := range []string{"", "lixo", snapMagic + "\x05ab", `{"version":1,"files":{}}`, `{"version":2}`} {
		if _, err := readSnapshot(strings.NewReader(bad)); err == nil {
			t.Fatalf("deveria recusar %q", bad)
		}
	}
}

// catalogDirMap é o CatalogDir de antes (sobre o mapa): o novo tem de listar exatamente igual.
func catalogDirMap(archives int, files map[string]fileMeta, dir string) []CatalogEntry {
	dir = path.Clean("/" + dir)
	prefix := dir + "/"
	if dir == "/" {
		prefix = "/"
	}
	here := archives - 1
	children := map[string]*CatalogEntry{}
	for p, m := range files {
		if !strings.HasPrefix(p, prefix) || p == dir {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		name, sub, deeper := strings.Cut(rest, "/")
		e := children[name]
		if e == nil {
			e = &CatalogEntry{Name: name}
			children[name] = e
		}
		if deeper && sub != "" {
			e.Dir = true
			if !fs.FileMode(m.Mode).IsDir() {
				e.Files++
				e.Size += m.Size
				if m.A == here {
					e.Here = true
				}
			}
			continue
		}
		mode := fs.FileMode(m.Mode)
		e.Dir = e.Dir || mode.IsDir()
		e.Link = mode&fs.ModeSymlink != 0
		e.Modified = time.Unix(0, m.MTime).Unix()
		if !mode.IsDir() {
			e.Size, e.Here = m.Size, m.A == here
		}
	}
	out := make([]CatalogEntry, 0, len(children))
	for _, e := range children {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func TestListagemDoCatalogoIgualAAnterior(t *testing.T) {
	want := randomTree(rand.New(rand.NewSource(3)), 4000)
	cat := &Snapshot{Archives: []string{"a", "b", "c"}, Files: indexOf(want)}
	dirs := []string{"", "/", "/d0", "/d1/d2", "/d3/d3/d3", "/d4/d0/d1/d2", "/nao/existe"}
	for p, m := range want {
		if fs.FileMode(m.Mode).IsDir() {
			dirs = append(dirs, p)
		}
	}
	for _, d := range dirs {
		got, exp := CatalogDir(cat, d), catalogDirMap(3, want, d)
		if !reflect.DeepEqual(got, exp) {
			t.Fatalf("pasta %q:\nnovo  %+v\nantigo %+v", d, got, exp)
		}
		n := 0
		cd := path.Clean("/" + d)
		for p, m := range want {
			if (cd == "/" || strings.HasPrefix(p, cd+"/")) && !fs.FileMode(m.Mode).IsDir() {
				n++
			}
		}
		if c := cat.Files.countFiles(cd); c != n {
			t.Fatalf("countFiles(%q) = %d, esperado %d", cd, c, n)
		}
	}
}

// Um retrato gravado pela 0.0.48 (JSON) continua valendo depois da atualização: o incremental não vira full.
func TestRetratoAntigoNoDisco(t *testing.T) {
	st, _ := NewState(t.TempDir())
	want := map[string]fileMeta{"/srv": {Mode: uint32(fs.ModeDir | 0o755)}, "/srv/a.txt": {Size: 3, MTime: 9, Ino: 4}}
	b, _ := json.Marshal(legacySnapshot{Version: snapshotVersion, Sig: "s", Chain: "c", Last: "l", Archives: []string{"c"}, Files: want})
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(b)
	zw.Close()
	if err := os.MkdirAll(filepath.Dir(st.snapshotPath(5)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.snapshotPath(5), gz.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	got := st.LoadSnapshot(5)
	if got == nil || got.Sig != "s" || !reflect.DeepEqual(filesMap(got.Files), want) {
		t.Fatalf("retrato antigo: %+v", got)
	}
	if err := st.SaveSnapshot(5, got); err != nil { // regravado no formato novo
		t.Fatal(err)
	}
	if again := st.LoadSnapshot(5); again == nil || !reflect.DeepEqual(filesMap(again.Files), want) {
		t.Fatal("retrato regravado ilegível")
	}
}
