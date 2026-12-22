//go:build !windows

package agentcore

import (
	"io/fs"
	"path/filepath"
)

// IsWindows diz se o agente roda no Windows.
const IsWindows = false

// rootOf: no Linux, a raiz é a própria base.
func rootOf(base, _ string) (dir, prefix string) { return base, "/" }

// rootJoin devolve o caminho real, no disco do agente, de um caminho lógico visto de base.
func rootJoin(base, logical string) string { return filepath.Join(base, logical) }

// splitWriteRoot separa a raiz de gravação do resto do caminho (no Linux, nada muda).
func splitWriteRoot(root, rel string) (string, string) { return root, rel }

// machineRoot diz se base é a máquina inteira (a raiz que, no Windows, lista as unidades).
func machineRoot(base string) bool { return false }

// listDrives: no Linux, não há unidades.
func listDrives() []string { return nil }

// logicalOf devolve o caminho lógico de um caminho real ("" se não houver).
func logicalOf(real string) string { return filepath.Clean(real) }

// ShowPath devolve o caminho como a pessoa o conhece na máquina.
func ShowPath(logical string) string { return logical }

// samePath compara caminhos lógicos.
func samePath(a, b string) bool { return a == b }

// liveBase devolve a base de onde ler a pasta de verdade (no Linux, a própria base).
func liveBase(base string) string { return base }

// ownTop é até onde subir procurando as pastas do agente.
func ownTop(top string) string { return top }

// systemEntry diz se um item do sistema fica de fora (só no Windows).
func systemEntry(string, fs.FileInfo) (bool, string) { return false, "" }

// systemDir diz se a pasta é do sistema e não pode receber backups (no Linux, forbiddenLocalDirs basta).
func systemDir(string) bool { return false }

// windowsDisks: só no Windows.
func windowsDisks() []Disk { return nil }
