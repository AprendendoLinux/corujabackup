//go:build windows

package agentcore

import (
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

// IsWindows diz se o agente roda no Windows.
const IsWindows = true

// driveOf separa a unidade de um caminho lógico: "/C/Users/ana" → ("C", "Users/ana", true).
func driveOf(logical string) (drive, rest string, ok bool) {
	s := strings.TrimPrefix(path.Clean("/"+logical), "/")
	d, rest, _ := strings.Cut(s, "/")
	if len(d) != 1 || !(d[0] >= 'A' && d[0] <= 'Z' || d[0] >= 'a' && d[0] <= 'z') {
		return "", "", false
	}
	return strings.ToUpper(d), rest, true
}

// machineRoot diz se base é a máquina inteira: "/" (a raiz lógica, que lista as unidades).
func machineRoot(base string) bool {
	return base == "/" || base == "" || strings.HasPrefix(base, shadowPrefix)
}

// rootOf: na máquina inteira, a raiz é a unidade do caminho (C:\) e o prefixo lógico, /C.
func rootOf(base, logical string) (dir, prefix string) {
	if !machineRoot(base) {
		return base, "/"
	}
	d, _, ok := driveOf(logical)
	if !ok {
		return `\\?\nenhuma-unidade`, "/" // "/" não é uma pasta de verdade no Windows: quem chama lista as unidades antes
	}
	return rootJoin(base, "/"+d), "/" + d
}

// rootJoin devolve o caminho real de um caminho lógico: /C/Users/ana → C:\Users\ana (ou, durante um backup com cópia de
// sombra, o mesmo caminho dentro da cópia de sombra da unidade C:).
func rootJoin(base, logical string) string {
	if !machineRoot(base) {
		return filepath.Join(base, filepath.FromSlash(logical))
	}
	d, rest, ok := driveOf(logical)
	if !ok {
		return `\\?\nenhuma-unidade`
	}
	vol := d + `:\`
	if strings.HasPrefix(base, shadowPrefix) {
		if dev := shadowDevice(base, d); dev != "" {
			vol = dev + `\`
		}
	}
	return vol + filepath.FromSlash(rest)
}

// splitWriteRoot: gravar na máquina inteira ("/") é gravar na unidade do caminho (C/Users/ana → C:\ e Users/ana).
func splitWriteRoot(root, rel string) (string, string) {
	if !machineRoot(root) {
		return root, rel
	}
	d, rest, ok := driveOf(rel)
	if !ok {
		return root, rel
	}
	return d + `:\`, rest
}

// listDrives devolve as unidades de disco (fixas e removíveis) da máquina: ["C", "D"].
func listDrives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		d := string(rune('A' + i))
		p, _ := windows.UTF16PtrFromString(d + `:\`)
		switch windows.GetDriveType(p) {
		case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
			out = append(out, d)
		}
	}
	return out
}

// logicalOf: C:\ProgramData\x → /C/ProgramData/x ("" fora de uma unidade com letra).
func logicalOf(real string) string {
	real = filepath.Clean(real)
	vol := filepath.VolumeName(real)
	if len(vol) != 2 || vol[1] != ':' {
		return ""
	}
	return path.Clean("/" + strings.ToUpper(vol[:1]) + "/" + filepath.ToSlash(strings.TrimPrefix(real, vol)))
}

// ShowPath: /C/Users/ana → C:\Users\ana.
func ShowPath(logical string) string {
	d, rest, ok := driveOf(logical)
	if !ok {
		return logical
	}
	return d + `:\` + filepath.FromSlash(rest)
}

// samePath compara caminhos lógicos sem diferenciar maiúsculas (como o NTFS).
func samePath(a, b string) bool { return strings.EqualFold(a, b) }

// ----------------------------------------------------------------------------------------------- cópias de sombra (VSS)

// shadowPrefix marca a base de um backup que lê das cópias de sombra: "vss:<id>". O id aponta para shadowSets.
const shadowPrefix = "vss:"

var shadowSets sync.Map // id → map[unidade]dispositivo (\\?\GLOBALROOT\Device\HarddiskVolumeShadowCopyN)

func shadowDevice(base, drive string) string {
	v, ok := shadowSets.Load(strings.TrimPrefix(base, shadowPrefix))
	if !ok {
		return ""
	}
	return v.(map[string]string)[drive]
}

// liveBase: lendo da cópia de sombra, a pasta de verdade fica na máquina inteira ("/").
func liveBase(base string) string {
	if strings.HasPrefix(base, shadowPrefix) {
		return "/"
	}
	return base
}

// ownTop: no Windows, sobe até a raiz da unidade.
func ownTop(string) string { return "" }

// arquivos do Windows que não são dados (memória virtual, hibernação) e pastas que o próprio Windows não deixa ler ou
// que só guardam dados internos dele (as cópias de sombra, os pontos de restauração): na raiz de cada unidade
var windowsSkipRoot = map[string]string{
	"pagefile.sys": "arquivo de memória virtual", "hiberfil.sys": "arquivo de hibernação", "swapfile.sys": "arquivo de memória virtual",
	"dumpstack.log.tmp": "arquivo temporário do Windows", "system volume information": "pasta interna do Windows (cópias de sombra e pontos de restauração)",
	"$recycle.bin": "lixeira", "config.msi": "pasta temporária do Windows Installer",
}

// systemEntry diz se o item fica de fora (e por quê, para o log; "" = sem registrar): os da lista acima e os pontos de
// junção e arquivos de nuvem (ModeIrregular): uma junção aponta para outra pasta que já é salva pelo caminho dela
// (C:\Documents and Settings → C:\Users), e um arquivo só de nuvem (OneDrive) seria baixado inteiro só para ser lido.
func systemEntry(logical string, info fs.FileInfo) (bool, string) {
	if _, rest, ok := driveOf(logical); ok && !strings.Contains(rest, "/") {
		if why, ok := windowsSkipRoot[strings.ToLower(rest)]; ok {
			return true, why
		}
	}
	if info.Mode()&fs.ModeIrregular != 0 {
		// atalhos de compatibilidade do próprio Windows ("Meus Vídeos", "Application Data"...): ocultos e de sistema,
		// apontam para pastas que já entram no backup; ficam de fora em silêncio (não poluem o log a cada execução)
		if a, ok := info.Sys().(*syscall.Win32FileAttributeData); ok &&
			a.FileAttributes&syscall.FILE_ATTRIBUTE_HIDDEN != 0 && a.FileAttributes&syscall.FILE_ATTRIBUTE_SYSTEM != 0 {
			return true, ""
		}
		if info.IsDir() {
			return true, ""
		}
		return true, "arquivo especial (atalho de pasta ou arquivo só na nuvem)"
	}
	return false, ""
}

// systemDir: a pasta do Windows, a dos programas e as internas da unidade não recebem backups.
func systemDir(logical string) bool {
	_, rest, ok := driveOf(logical)
	if !ok {
		return false
	}
	first, _, _ := strings.Cut(strings.ToLower(rest), "/")
	switch first {
	case "windows", "program files", "program files (x86)", "system volume information", "$recycle.bin":
		return true
	}
	return false
}

// windowsDisks devolve as unidades com o espaço de cada uma (Path = /C).
func windowsDisks() []Disk {
	var out []Disk
	for _, d := range listDrives() {
		root := d + `:\`
		free, total, used, ro, err := diskSpace(root)
		if err != nil || total == 0 {
			continue
		}
		fsName := ""
		if p, err := windows.UTF16PtrFromString(root); err == nil {
			buf := make([]uint16, 64)
			if windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &buf[0], uint32(len(buf))) == nil {
				fsName = strings.ToLower(windows.UTF16ToString(buf))
			}
		}
		out = append(out, Disk{Path: "/" + d, FS: fsName, Total: total, Free: free, Used: used, RO: ro})
	}
	return out
}
