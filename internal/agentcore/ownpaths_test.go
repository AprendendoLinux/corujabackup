package agentcore

import (
	"os"
	"path/filepath"
	"testing"
)

// No contêiner: /var/lib/coruja-agent é a pasta /srv/coruja-agente da máquina, que aparece em /host/srv/coruja-agente.
// Simula com pastas reais: a mesma pasta acessível pelos dois caminhos (via link simbólico basta para a identidade).
func TestOwnHostPaths(t *testing.T) {
	tmp := t.TempDir()
	host := filepath.Join(tmp, "host")
	real := filepath.Join(host, "srv", "coruja-agente")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(tmp, "data")
	if err := os.Symlink(real, data); err != nil {
		t.Fatal(err)
	}
	mounts := []bindMount{
		{dev: "8:1", root: "/", point: host},                  // a raiz da máquina em /host
		{dev: "8:1", root: "/srv/coruja-agente", point: data}, // -v /srv/coruja-agente:/var/lib/coruja-agent
	}
	got := ownHostPaths(mounts, host, data)
	if len(got) != 1 || got[0] != "/srv/coruja-agente" {
		t.Fatalf("ownHostPaths = %v", got)
	}
	// fora de contêiner: o caminho é o mesmo
	if got := ownHostPaths(nil, "/", real); len(got) != 1 || got[0] != real {
		t.Fatalf("sem contêiner = %v", got)
	}
	// listagem: marca a pasta e quem a contém
	r := BrowseResult{Path: "/srv", Entries: []BrowseEntry{{Name: "coruja-agente", Dir: true}, {Name: "www", Dir: true}}}
	r.markOwn([]string{"/srv/coruja-agente"})
	if !r.Entries[0].Own || r.Entries[1].Own || r.Entries[1].HasOwn {
		t.Fatalf("markOwn = %+v", r.Entries)
	}
	r = BrowseResult{Path: "/", Entries: []BrowseEntry{{Name: "srv", Dir: true}}}
	r.markOwn([]string{"/srv/coruja-agente"})
	if !r.Entries[0].HasOwn {
		t.Fatalf("markOwn raiz = %+v", r.Entries)
	}
}
