package agentcore

// Navegação pelas pastas do agente, para a interface web oferecer "clicar e selecionar" em vez de digitar caminhos.
// Só lista nomes (nunca conteúdo), não segue links simbólicos e, na origem dos backups, respeita CORUJA_ALLOWED_PATHS.

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	// BrowseHost é a origem dos backups (o servidor do agente); BrowseBackups é a pasta de backups do agente.
	BrowseHost    = "host"
	BrowseBackups = "backups"
	// BrowseDiskArea é o servidor visto para ESCOLHER a pasta do backup local (só pastas, com o espaço disponível).
	BrowseDiskArea = "disk"

	maxBrowseEntries = 3000
)

// BrowseRequest é o pedido do Server ("fs_list").
type BrowseRequest struct {
	Area string `json:"area"`
	Path string `json:"path"`
}

// BrowseEntry é um item de uma pasta.
type BrowseEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Link bool   `json:"link,omitempty"`
	Size int64  `json:"size,omitempty"`
	// pastas do próprio agente (0.0.60): Own = é uma delas (não pode ser escolhida); HasOwn = tem uma delas dentro
	// (pode ser escolhida; a do agente fica de fora sozinha)
	Own    bool `json:"own,omitempty"`
	HasOwn bool `json:"has_own,omitempty"`
}

// BrowseResult é a listagem de uma pasta (pastas primeiro, em ordem alfabética).
type BrowseResult struct {
	Path      string        `json:"path"`
	Entries   []BrowseEntry `json:"entries"`
	Truncated bool          `json:"truncated,omitempty"`
	// só na área "disk"
	Free    int64  `json:"free,omitempty"`
	Total   int64  `json:"total,omitempty"`
	Used    int64  `json:"used,omitempty"`
	Exists  bool   `json:"exists,omitempty"`
	Blocked string `json:"blocked,omitempty"` // por que esta pasta não pode ser escolhida
	Disks   []Disk `json:"disks,omitempty"`   // partições montadas na máquina, com o uso de cada uma
	Mount   string `json:"mount,omitempty"`   // partição (ponto de montagem) onde a pasta fica: é dela o espaço informado
	FS      string `json:"fs,omitempty"`
	// OwnPaths: onde ficam, na máquina, as pastas do próprio agente (dados e backups), que nunca entram num backup (0.0.60)
	OwnPaths []string `json:"own_paths,omitempty"`
}

// markOwn marca, na listagem, as pastas do agente e as que as contêm.
func (r *BrowseResult) markOwn(own []string) {
	r.OwnPaths = own
	for i := range r.Entries {
		e := &r.Entries[i]
		if !e.Dir {
			continue
		}
		full := path.Join(r.Path, e.Name)
		for _, o := range own {
			if o == full {
				e.Own = true
			} else if strings.HasPrefix(o, strings.TrimSuffix(full, "/")+"/") {
				e.HasOwn = true
			}
		}
	}
}

// Disk é uma partição (sistema de arquivos real) montada na máquina do agente.
type Disk struct {
	Path  string `json:"path"` // ponto de montagem, como o usuário o conhece (ex.: /, /boot, /mnt/hd2)
	FS    string `json:"fs"`
	Total int64  `json:"total"`
	Free  int64  `json:"free"`
	Used  int64  `json:"used"`
	RO    bool   `json:"read_only,omitempty"`
}

// pastas que o job pode usar como destino local (mesma regra que o Server aplica ao salvar o job)
var subdirNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// leadsToAllowed informa se p é permitido ou é caminho até algo permitido.
func leadsToAllowed(allowed []string, p string) bool {
	if PathAllowed(allowed, p) {
		return true
	}
	for _, a := range allowed {
		a = path.Clean("/" + strings.TrimPrefix(strings.TrimSpace(a), "/"))
		if p == "/" || strings.HasPrefix(a, p+"/") {
			return true
		}
	}
	return false
}

// Browse lista uma pasta. base é a raiz real no disco do agente; os caminhos do pedido são relativos a ela.
func Browse(base string, req BrowseRequest, allowed []string) (BrowseResult, error) {
	logical := path.Clean("/" + strings.TrimSpace(req.Path))
	res := BrowseResult{Path: logical, Entries: []BrowseEntry{}}
	if strings.ContainsRune(logical, 0) {
		return res, errors.New("caminho inválido")
	}
	if req.Area == BrowseBackups {
		allowed = nil
	}
	if !leadsToAllowed(allowed, logical) {
		return res, fmt.Errorf("o caminho %q não é permitido por este agente (CORUJA_ALLOWED_PATHS)", logical)
	}
	if IsWindows && machineRoot(base) && logical == "/" { // a raiz do Windows: as unidades
		for _, d := range listDrives() {
			if leadsToAllowed(allowed, "/"+d) {
				res.Entries = append(res.Entries, BrowseEntry{Name: d, Dir: true})
			}
		}
		return res, nil
	}
	root, rel, _, err := openLogical(base, logical) // nada abaixo daqui consegue sair da raiz
	if err != nil {
		return res, fmt.Errorf("não foi possível abrir %s: %w", ShowPath(logical), err)
	}
	defer root.Close()
	if rel != "." {
		// nenhum trecho pode ser link: um atalho dentro de uma pasta permitida não pode revelar o que está fora dela
		cur := ""
		for _, seg := range strings.Split(rel, "/") {
			cur = path.Join(cur, seg)
			st, err := root.Lstat(cur)
			if errors.Is(err, fs.ErrNotExist) {
				return res, fmt.Errorf("a pasta %s não existe no agente", ShowPath(logical))
			}
			if err != nil {
				return res, fmt.Errorf("sem acesso a %s", ShowPath(logical))
			}
			if !st.IsDir() {
				return res, fmt.Errorf("%s não é uma pasta", ShowPath(logical))
			}
		}
	}
	d, err := root.Open(rel)
	if err != nil {
		return res, fmt.Errorf("sem acesso a %s", logical)
	}
	defer d.Close()
	items, err := d.ReadDir(-1)
	if err != nil {
		return res, fmt.Errorf("não foi possível listar %s", logical)
	}
	for _, it := range items {
		full := path.Join(logical, it.Name())
		if !leadsToAllowed(allowed, full) {
			continue
		}
		if IsWindows { // o que nunca entra num backup (pagefile.sys, junções...) nem aparece para escolher
			if info, err := it.Info(); err == nil {
				if skip, _ := systemEntry(full, info); skip {
					continue
				}
			}
		}
		e := BrowseEntry{Name: it.Name(), Dir: it.IsDir(), Link: it.Type()&fs.ModeSymlink != 0}
		if req.Area == BrowseDiskArea {
			if !e.Dir || slices.Contains(forbiddenLocalDirs, full) {
				continue
			}
		}
		if req.Area == BrowseBackups {
			// aqui só interessam pastas que podem virar destino de um job
			if !e.Dir || !subdirNameRE.MatchString(e.Name) || strings.HasPrefix(e.Name, ".") || (logical == "/" && e.Name == "restores") {
				continue
			}
		}
		if it.Type().IsRegular() {
			if info, err := it.Info(); err == nil {
				e.Size = info.Size()
			}
		}
		res.Entries = append(res.Entries, e)
	}
	sort.Slice(res.Entries, func(i, j int) bool {
		a, b := res.Entries[i], res.Entries[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	if len(res.Entries) > maxBrowseEntries {
		res.Entries, res.Truncated = res.Entries[:maxBrowseEntries], true
	}
	return res, nil
}
