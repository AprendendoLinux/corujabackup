package agentcore

// Retrato compacto (0.0.49): o retrato do incremental e o catálogo de cada backup guardavam os itens num mapa do Go com
// o caminho completo como chave, ~1,2 KB por arquivo no pico (1 milhão de arquivos ≈ 1,7 GB). Agora os itens ficam
// agrupados por pasta: o caminho de cada pasta é guardado uma vez, os nomes ficam lado a lado num único bloco de bytes e
// os dados de cada item numa estrutura enxuta; a busca é binária dentro da pasta. No disco, o retrato é gravado e lido
// em fluxo num formato binário (pasta, nomes e dados), sem montar o JSON inteiro na memória; os retratos e catálogos
// antigos (JSON) continuam legíveis, também em fluxo.

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"unsafe"
)

// fileIndex guarda caminho lógico → fileMeta.
type fileIndex struct {
	dirs    map[string]int32 // caminho da pasta → número
	dirPath []string
	dirEnts [][]int32 // por pasta: os itens dela, em ordem de nome
	names   []byte    // nomes de todos os itens, um atrás do outro
	ents    []idxEnt
	ext     []metaExt // só nos backups em pasta (SHA-256, dono e destino do link); nil nos outros
}

type idxEnt struct {
	Size, MTime, CTime int64
	Ino, Dev           uint64
	off                uint32 // nome em names
	dir                int32
	Mode               uint32
	A, B               int32
	nlen               uint16
}

type metaExt struct {
	H, L string
	U, G int32
}

func newFileIndex() *fileIndex { return &fileIndex{dirs: map[string]int32{}} }

// newFileIndexLike reserva espaço para um índice do tamanho de base (+5%): o retrato do próximo backup quase sempre
// tem o mesmo tamanho do anterior, e assim as listas não dobram de tamanho (e de memória) enquanto crescem.
func newFileIndexLike(base *fileIndex) *fileIndex {
	if base == nil || base.Len() == 0 {
		return newFileIndex()
	}
	n := base.Len() + base.Len()/20
	return &fileIndex{dirs: make(map[string]int32, len(base.dirs)), ents: make([]idxEnt, 0, n),
		names: make([]byte, 0, len(base.names)+len(base.names)/20)}
}

// splitPath separa "/a/b/c" em "/a/b" e "c" ("/a" fica "/" e "a"; "/" fica "/" e "").
func splitPath(p string) (string, string) {
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return "/", strings.TrimPrefix(p, "/")
	}
	return p[:i], p[i+1:]
}

func joinPath(dir, name string) string {
	if dir == "/" {
		return "/" + name
	}
	return dir + "/" + name
}

func (x *fileIndex) name(e *idxEnt) string {
	return string(x.names[e.off : e.off+uint32(e.nlen)])
}

// nameCmp compara o nome de um item com s, sem criar string.
func (x *fileIndex) nameCmp(e *idxEnt, s string) int {
	return strings.Compare(unsafeString(x.names[e.off:e.off+uint32(e.nlen)]), s)
}

func (x *fileIndex) Len() int {
	if x == nil {
		return 0
	}
	return len(x.ents)
}

// find devolve a posição do nome na lista da pasta e se ele está lá.
func (x *fileIndex) find(list []int32, name string) (int, bool) {
	i := sort.Search(len(list), func(k int) bool { return x.nameCmp(&x.ents[list[k]], name) >= 0 })
	return i, i < len(list) && x.nameCmp(&x.ents[list[i]], name) == 0
}

func (x *fileIndex) Get(p string) (fileMeta, bool) {
	if x == nil {
		return fileMeta{}, false
	}
	dir, name := splitPath(p)
	d, ok := x.dirs[dir]
	if !ok {
		return fileMeta{}, false
	}
	list := x.dirEnts[d]
	i, ok := x.find(list, name)
	if !ok {
		return fileMeta{}, false
	}
	return x.meta(list[i]), true
}

func (x *fileIndex) meta(i int32) fileMeta {
	e := &x.ents[i]
	m := fileMeta{Size: e.Size, MTime: e.MTime, CTime: e.CTime, Ino: e.Ino, Dev: e.Dev, Mode: e.Mode, A: int(e.A), B: int(e.B)}
	if x.ext != nil {
		xe := &x.ext[i]
		m.H, m.L, m.U, m.G = xe.H, xe.L, int(xe.U), int(xe.G)
	}
	return m
}

func (x *fileIndex) put(i int32, m fileMeta) {
	e := &x.ents[i]
	e.Size, e.MTime, e.CTime, e.Ino, e.Dev, e.Mode, e.A, e.B = m.Size, m.MTime, m.CTime, m.Ino, m.Dev, m.Mode, int32(m.A), int32(m.B)
	if x.ext == nil && (m.H != "" || m.L != "" || m.U != 0 || m.G != 0) {
		x.ext = make([]metaExt, len(x.ents), cap(x.ents))
	}
	if x.ext != nil {
		x.ext[i] = metaExt{H: m.H, L: m.L, U: int32(m.U), G: int32(m.G)}
	}
}

// Set grava (ou substitui) um item.
func (x *fileIndex) Set(p string, m fileMeta) {
	dir, name := splitPath(p)
	d, ok := x.dirs[dir]
	if !ok {
		d = int32(len(x.dirPath))
		x.dirs[dir] = d
		x.dirPath = append(x.dirPath, dir)
		x.dirEnts = append(x.dirEnts, nil)
	}
	list := x.dirEnts[d]
	pos := len(list)
	// quase sempre os nomes chegam em ordem (a varredura lê cada pasta em ordem alfabética)
	if pos > 0 && x.nameCmp(&x.ents[list[pos-1]], name) >= 0 {
		var found bool
		if pos, found = x.find(list, name); found {
			x.put(list[pos], m)
			return
		}
	}
	if len(name) > 0xffff {
		name = name[:0xffff] // nenhum sistema de arquivos aceita nomes desse tamanho
	}
	i := int32(len(x.ents))
	x.ents = append(x.ents, idxEnt{off: uint32(len(x.names)), nlen: uint16(len(name)), dir: d})
	if x.ext != nil {
		x.ext = append(x.ext, metaExt{})
	}
	x.names = append(x.names, name...)
	x.put(i, m)
	list = append(list, 0)
	copy(list[pos+1:], list[pos:])
	list[pos] = i
	x.dirEnts[d] = list
}

// Range percorre todos os itens (sem ordem definida) até fn devolver false.
func (x *fileIndex) Range(fn func(p string, m fileMeta) bool) {
	if x == nil {
		return
	}
	for i := range x.ents {
		e := &x.ents[i]
		if !fn(joinPath(x.dirPath[e.dir], x.name(e)), x.meta(int32(i))) {
			return
		}
	}
}

// under percorre as pastas iguais a dir ou dentro dela (dir "/" = todas), com os itens de cada uma.
func (x *fileIndex) under(dir string, fn func(dirPath string, items []int32)) {
	if x == nil {
		return
	}
	prefix := dir + "/"
	if dir == "/" {
		prefix = "/"
	}
	for dp, d := range x.dirs {
		if dp == dir || strings.HasPrefix(dp, prefix) {
			fn(dp, x.dirEnts[d])
		}
	}
}

// countFiles conta os itens que não são pastas em dir e abaixo dela.
func (x *fileIndex) countFiles(dir string) int {
	n := 0
	x.under(dir, func(_ string, items []int32) {
		for _, i := range items {
			if !fs.FileMode(x.ents[i].Mode).IsDir() {
				n++
			}
		}
	})
	return n
}

// indexOf monta um índice a partir de um mapa (testes e conversões).
func indexOf(m map[string]fileMeta) *fileIndex {
	x := newFileIndex()
	for p, v := range m {
		x.Set(p, v)
	}
	return x
}

// ---------------------------------------------------------------- no disco

// snapMagic abre o formato binário (0.0.49); o formato antigo é um JSON (começa com "{").
const snapMagic = "CORUJA-SNAP-3\n"

// writeSnapshot grava o retrato em fluxo: o cabeçalho (JSON com tudo menos os itens) e, por pasta (em ordem), o caminho
// e os itens dela.
func writeSnapshot(w io.Writer, snap *Snapshot) error {
	bw := bufio.NewWriterSize(w, 256<<10)
	head, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	var buf [binary.MaxVarintLen64]byte
	uv := func(v uint64) { bw.Write(buf[:binary.PutUvarint(buf[:], v)]) }
	sv := func(v int64) { bw.Write(buf[:binary.PutVarint(buf[:], v)]) }
	str := func(s string) { uv(uint64(len(s))); bw.WriteString(s) }
	bw.WriteString(snapMagic)
	str(string(head))
	x := snap.Files
	if x == nil {
		x = newFileIndex()
	}
	order := make([]int32, 0, len(x.dirPath))
	for d := range x.dirPath {
		if len(x.dirEnts[d]) > 0 {
			order = append(order, int32(d))
		}
	}
	sort.Slice(order, func(i, j int) bool { return x.dirPath[order[i]] < x.dirPath[order[j]] })
	uv(uint64(len(x.ents))) // totais, para quem lê reservar a memória de uma vez
	uv(uint64(len(x.names)))
	uv(uint64(len(order)))
	for _, d := range order {
		str(x.dirPath[d])
		list := x.dirEnts[d]
		uv(uint64(len(list)))
		for _, i := range list {
			e := &x.ents[i]
			uv(uint64(e.nlen))
			bw.Write(x.names[e.off : e.off+uint32(e.nlen)])
			uv(uint64(e.Size))
			sv(e.MTime)
			sv(e.CTime)
			uv(e.Ino)
			uv(e.Dev)
			uv(uint64(e.Mode))
			sv(int64(e.A))
			sv(int64(e.B))
			if x.ext != nil && x.ext[i] != (metaExt{}) {
				xe := x.ext[i]
				bw.WriteByte(1)
				str(xe.H)
				str(xe.L)
				sv(int64(xe.U))
				sv(int64(xe.G))
			} else {
				bw.WriteByte(0)
			}
		}
	}
	return bw.Flush()
}

// writeSnapshotJSON grava o retrato no formato JSON de antes (o catálogo que vai dentro dos backups em pasta, que
// qualquer agente precisa ler), item a item, sem montar o JSON inteiro na memória.
func writeSnapshotJSON(w io.Writer, snap *Snapshot) error {
	bw := bufio.NewWriterSize(w, 256<<10)
	head, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	bw.Write(head[:len(head)-1]) // sem o "}" final
	bw.WriteString(`,"files":{`)
	first := true
	var ferr error
	snap.Files.Range(func(p string, m fileMeta) bool {
		k, _ := json.Marshal(p)
		v, err := json.Marshal(m)
		if err != nil {
			ferr = err
			return false
		}
		if !first {
			bw.WriteByte(',')
		}
		first = false
		bw.Write(k)
		bw.WriteByte(':')
		bw.Write(v)
		return true
	})
	if ferr != nil {
		return ferr
	}
	bw.WriteString("}}\n")
	return bw.Flush()
}

var errSnapFormat = errors.New("catálogo ilegível ou de formato antigo")

// snapReader lê o formato binário em fluxo.
type snapReader struct {
	br  *bufio.Reader
	err error
}

func (r *snapReader) uv() uint64 {
	v, err := binary.ReadUvarint(r.br)
	if err != nil && r.err == nil {
		r.err = err
	}
	return v
}

func (r *snapReader) sv() int64 {
	v, err := binary.ReadVarint(r.br)
	if err != nil && r.err == nil {
		r.err = err
	}
	return v
}

func (r *snapReader) bytesN(n uint64) []byte {
	if n > 1<<30 {
		r.err = errSnapFormat
		return nil
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r.br, b); err != nil && r.err == nil {
		r.err = err
	}
	return b
}

func (r *snapReader) str() string { return string(r.bytesN(r.uv())) }

// item lê um item (nome e dados).
func (r *snapReader) item() ([]byte, fileMeta) {
	name := r.bytesN(r.uv())
	m := fileMeta{Size: int64(r.uv()), MTime: r.sv(), CTime: r.sv(), Ino: r.uv(), Dev: r.uv(), Mode: uint32(r.uv()), A: int(r.sv()), B: int(r.sv())}
	flag, err := r.br.ReadByte()
	if err != nil {
		if r.err == nil {
			r.err = err
		}
		return name, m
	}
	if flag == 1 {
		m.H, m.L, m.U, m.G = r.str(), r.str(), int(r.sv()), int(r.sv())
	}
	return name, m
}

// open confere o formato e lê o cabeçalho; devolve o leitor (nil no formato JSON antigo).
func openSnap(br *bufio.Reader) (*snapReader, *Snapshot, error) {
	first, err := br.Peek(1)
	if err != nil {
		return nil, nil, errSnapFormat
	}
	if first[0] == '{' {
		return nil, nil, nil
	}
	magic := make([]byte, len(snapMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != snapMagic {
		return nil, nil, errSnapFormat
	}
	r := &snapReader{br: br}
	var snap Snapshot
	if err := json.Unmarshal(r.bytesN(r.uv()), &snap); err != nil || r.err != nil || snap.Version != snapshotVersion {
		return nil, nil, errSnapFormat
	}
	return r, &snap, nil
}

// readSnapshot lê os dois formatos: o binário (0.0.49) e o JSON de antes, este em fluxo (item a item).
func readSnapshot(rd io.Reader) (*Snapshot, error) {
	br := bufio.NewReaderSize(rd, 256<<10)
	r, snap, err := openSnap(br)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return readSnapshotJSON(br)
	}
	total, nameBytes := r.uv(), r.uv()
	x := newFileIndex()
	if total <= 1<<28 && nameBytes <= 1<<32 && r.err == nil {
		x.ents, x.names = make([]idxEnt, 0, total), make([]byte, 0, nameBytes)
	}
	nd := r.uv()
	for d := uint64(0); d < nd && r.err == nil; d++ {
		dir := r.str()
		n := r.uv()
		for k := uint64(0); k < n && r.err == nil; k++ {
			name, m := r.item()
			x.Set(joinPath(dir, unsafeString(name)), m)
		}
	}
	if r.err != nil {
		return nil, fmt.Errorf("%w: %v", errSnapFormat, r.err)
	}
	snap.Files = x
	return snap, nil
}

// lookupSnapshot procura um único item lendo o retrato em fluxo, sem montar o índice: as pastas estão em ordem no
// arquivo, então a leitura para assim que passa da pasta do item. No formato JSON antigo, lê tudo (ok = o retrato foi
// lido; found = o item está nele).
func lookupSnapshot(rd io.Reader, p string) (m fileMeta, found bool, err error) {
	br := bufio.NewReaderSize(rd, 256<<10)
	r, _, err := openSnap(br)
	if err != nil {
		return m, false, err
	}
	if r == nil {
		snap, err := readSnapshotJSON(br)
		if err != nil {
			return m, false, err
		}
		m, found = snap.Files.Get(p)
		return m, found, nil
	}
	wantDir, wantName := splitPath(p)
	r.uv()
	r.uv()
	nd := r.uv()
	for d := uint64(0); d < nd && r.err == nil; d++ {
		dir := r.str()
		if dir > wantDir {
			break
		}
		n := r.uv()
		for k := uint64(0); k < n && r.err == nil; k++ {
			name, meta := r.item()
			if dir == wantDir && string(name) == wantName {
				return meta, true, nil
			}
		}
		if dir == wantDir {
			break
		}
	}
	if r.err != nil {
		return m, false, fmt.Errorf("%w: %v", errSnapFormat, r.err)
	}
	return m, false, nil
}

// readSnapshotJSON lê o formato antigo item a item (sem guardar o JSON inteiro nem um mapa com todos os itens).
func readSnapshotJSON(r io.Reader) (*Snapshot, error) {
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errSnapFormat
	}
	var snap Snapshot
	x := newFileIndex()
	sawFiles := false
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, errSnapFormat
		}
		key, _ := t.(string)
		var v any
		switch key {
		case "files":
			if t, err := dec.Token(); err != nil || t != json.Delim('{') {
				if t == nil { // "files": null
					continue
				}
				return nil, errSnapFormat
			}
			sawFiles = true
			for dec.More() {
				t, err := dec.Token()
				if err != nil {
					return nil, errSnapFormat
				}
				p, _ := t.(string)
				var m fileMeta
				if err := dec.Decode(&m); err != nil {
					return nil, errSnapFormat
				}
				x.Set(p, m)
			}
			if _, err := dec.Token(); err != nil {
				return nil, errSnapFormat
			}
			continue
		case "version":
			v = &snap.Version
		case "sig":
			v = &snap.Sig
		case "chain":
			v = &snap.Chain
		case "full_day":
			v = &snap.FullDay
		case "last":
			v = &snap.Last
		case "archives":
			v = &snap.Archives
		case "blocks":
			v = &snap.Blocks
		}
		if err := dec.Decode(&v); err != nil {
			return nil, errSnapFormat
		}
	}
	if !sawFiles || snap.Version != snapshotVersion {
		return nil, errSnapFormat
	}
	snap.Files = x
	return &snap, nil
}

// unsafeString vê os bytes como string sem copiar (só para leitura imediata: comparar ou concatenar).
func unsafeString(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }
