package agentcore

// Caminhos "lógicos" do agente: sempre com "/" e absolutos, como o painel mostra e os backups guardam. No Linux são os
// caminhos da máquina (/srv/app). No Windows (0.0.91), cada unidade é a primeira pasta: C:\Users\ana é /C/Users/ana, e a
// raiz "/" lista as unidades. O painel mostra os do Windows como C:\Users\ana. Assim o resto do agente (exclusões,
// catálogo, retrato do incremental, nomes dentro do .tar.gz, restauração) trata os dois sistemas do mesmo jeito.

import (
	"os"
	"path"
	"strings"
)

// openLogical abre a raiz (os.Root) que contém o caminho lógico e devolve o caminho relativo a ela ("." = ela mesma) e o
// caminho lógico da própria raiz (para remontar o caminho lógico de cada item: path.Join(prefix, rel)).
func openLogical(base, logical string) (r *os.Root, rel, prefix string, err error) {
	dir, prefix := rootOf(base, logical)
	if r, err = os.OpenRoot(dir); err != nil {
		return nil, "", "", err
	}
	rel = strings.TrimPrefix(strings.TrimPrefix(logical, prefix), "/")
	if rel == "" {
		rel = "."
	}
	return r, rel, prefix, nil
}

// joinLogical remonta o caminho lógico de um item visto de uma raiz aberta por openLogical.
func joinLogical(prefix, rel string) string { return path.Clean(prefix + "/" + rel) }
