//go:build windows

package agentcore

// Testes do agente no Windows (0.0.91), rodados num Windows de verdade (GitHub Actions, windows-latest): caminhos com
// unidade, exclusões no formato do Windows, unidades na navegação, backup com cópia de sombra (VSS) de um arquivo
// aberto sem compartilhamento e a restauração no local original e numa pasta.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/AprendendoLinux/corujabackup/internal/diskspace"
)

func TestWindowsCaminhos(t *testing.T) {
	if d, rest, ok := driveOf("/c/Users/ana"); !ok || d != "C" || rest != "Users/ana" {
		t.Fatalf("driveOf: %q %q %v", d, rest, ok)
	}
	if _, _, ok := driveOf("/Users"); ok {
		t.Fatal("driveOf aceitou um caminho sem unidade")
	}
	if got := rootJoin("/", "/C/Users/ana/x.txt"); got != `C:\Users\ana\x.txt` {
		t.Fatalf("rootJoin: %q", got)
	}
	if got := rootJoin("/", "/D"); got != `D:\` {
		t.Fatalf("rootJoin da unidade: %q", got)
	}
	if got := ShowPath("/C/Users/ana"); got != `C:\Users\ana` {
		t.Fatalf("ShowPath: %q", got)
	}
	if got := logicalOf(`c:\ProgramData\Coruja Backup`); got != "/C/ProgramData/Coruja Backup" {
		t.Fatalf("logicalOf: %q", got)
	}
	if got := winPattern(`C:\Users\*\AppData\Local\Temp\`); got != "/C/Users/*/AppData/Local/Temp/" {
		t.Fatalf("winPattern: %q", got)
	}
	ex := NewExcluder([]string{`C:\Users\*\AppData\Local\Temp\`, "*.TMP", `D:\Dados\cache`})
	for _, c := range []struct {
		p   string
		dir bool
		out bool
	}{
		{"/C/Users/ana/AppData/Local/Temp", true, true},
		{"/C/users/ANA/appdata/local/temp", true, true}, // o NTFS não diferencia maiúsculas
		{"/C/Users/ana/notas.tmp", false, true},
		{"/D/Dados/Cache", false, true},
		{"/C/Users/ana/Documentos", true, false},
	} {
		if got := ex.MatchEntry(c.p, c.dir); got != c.out {
			t.Errorf("exclusão de %s: %v, esperado %v", c.p, got, c.out)
		}
	}
	st, err := os.Stat(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if skip, _ := systemEntry("/C/pagefile.sys", st); !skip {
		t.Fatal("pagefile.sys deveria ficar de fora")
	}
	if skip, _ := systemEntry("/C/Users/pagefile.sys", st); skip {
		t.Fatal("só o pagefile.sys da raiz da unidade fica de fora")
	}
	if !systemDir("/C/Windows/Temp") || systemDir("/D/Backups") {
		t.Fatal("systemDir")
	}
	if !processAlive(os.Getpid()) || processAlive(999999) {
		t.Fatal("processAlive")
	}
	// liberar permissões (restauração): os Usuários autenticados ganham acesso, herdado pelo que está dentro
	od := t.TempDir()
	write(t, filepath.Join(od, "sub", "a.txt"), "x")
	if err := openForAll(od); err != nil {
		t.Fatalf("openForAll: %v", err)
	}
	if sd, err := windows.GetNamedSecurityInfo(filepath.Join(od, "sub", "a.txt"), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION); err != nil || !strings.Contains(sd.String(), ";;;AU)") {
		t.Fatalf("o arquivo de dentro deveria herdar o acesso dos Usuários autenticados: %v %v", sd, err)
	}
	u, err := diskspace.Of(`C:\`)
	if err != nil || u.Total <= 0 || u.Free <= 0 {
		t.Fatalf("espaço em C:: %+v %v", u, err)
	}
}

func TestWindowsNavegacao(t *testing.T) {
	res, err := Browse("/", BrowseRequest{Area: BrowseHost, Path: "/"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range res.Entries {
		found = found || (e.Name == "C" && e.Dir)
	}
	if !found {
		t.Fatalf("a raiz deveria listar a unidade C: %+v", res.Entries)
	}
	res, err = Browse("/", BrowseRequest{Area: BrowseHost, Path: "/C"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range res.Entries {
		names[strings.ToLower(e.Name)] = true
	}
	if !names["windows"] || !names["users"] {
		t.Fatalf("C: deveria ter Windows e Users: %v", names)
	}
	if names["pagefile.sys"] || names["system volume information"] {
		t.Fatalf("itens do sistema não aparecem para escolher: %v", names)
	}
	disk, err := BrowseDisk("/", "/", nil)
	if err != nil || len(disk.Disks) == 0 || disk.Blocked == "" {
		t.Fatalf("escolha da pasta local na raiz: %+v %v", disk, err)
	}
	disk, err = BrowseDisk("/", "/C/coruja-ainda-nao-existe/backups", nil)
	if err != nil || disk.Exists || disk.Total == 0 || disk.Mount != "/C" {
		t.Fatalf("pasta local que ainda não existe: %+v %v", disk, err)
	}
	if disk, _ := BrowseDisk("/", "/C/Windows", nil); disk.Blocked == "" {
		t.Fatal("C:\\Windows não pode receber backups")
	}
}

// TestWindowsBackupComCopiaDeSombra: um arquivo aberto sem compartilhamento (como o .pst do Outlook) não pode ser lido
// direto; pela cópia de sombra, entra no backup inteiro.
func TestWindowsBackupComCopiaDeSombra(t *testing.T) {
	dir := t.TempDir()
	logical := logicalOf(dir)
	if logical == "" {
		t.Fatalf("pasta temporária sem unidade: %s", dir)
	}
	write(t, filepath.Join(dir, "docs", "relatório.txt"), "conteúdo com acentuação")
	write(t, filepath.Join(dir, "docs", "Cache", "x.bin"), "fica de fora")
	write(t, filepath.Join(dir, "aberto.pst"), "caixa de correio")
	// aberto sem compartilhamento: ninguém mais consegue ler enquanto estiver assim
	p, _ := windows.UTF16PtrFromString(filepath.Join(dir, "aberto.pst"))
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if _, err := os.ReadFile(filepath.Join(dir, "aberto.pst")); err == nil {
		t.Fatal("o arquivo deveria estar bloqueado")
	}

	var logs []string
	hk := Hooks{Logf: func(l, f string, a ...any) { logs = append(logs, l+": "+fmt.Sprintf(f, a...)) }}
	job := FilesJob{Name: "Windows", Paths: []string{logical}, Excludes: []string{dir + `\docs\cache\`}, Subdir: "win", Keep: 3}

	// sem a cópia de sombra: o arquivo aberto fica de fora, com aviso
	bk := t.TempDir()
	res, err := RunFiles(context.Background(), job, "/", bk, time.UTC, time.Now(), hk)
	if err != nil {
		t.Fatal(err)
	}
	direto := listTar(t, res.OutputPath)
	rel := strings.TrimPrefix(logical, "/")
	if _, ok := direto[rel+"/aberto.pst"]; ok || res.Warnings == 0 {
		t.Fatalf("sem VSS, o arquivo aberto não deveria entrar (avisos: %d): %v", res.Warnings, keys(direto))
	}

	// com a cópia de sombra
	c := &Core{cfg: Config{HostRoot: "/"}, log: nil}
	base, release := c.sourceBase(context.Background(), job.Paths, hk)
	if !strings.HasPrefix(base, shadowPrefix) {
		t.Fatalf("a cópia de sombra não foi criada: %s", strings.Join(logs, "\n"))
	}
	res, err = RunFiles(context.Background(), job, base, bk, time.UTC, time.Now().Add(time.Minute), hk)
	release()
	if err != nil {
		t.Fatal(err)
	}
	got := listTar(t, res.OutputPath)
	if got[rel+"/aberto.pst"] != "caixa de correio" {
		t.Fatalf("com VSS, o arquivo aberto deveria entrar: %v\n%s", keys(got), strings.Join(logs, "\n"))
	}
	if got[rel+"/docs/relatório.txt"] != "conteúdo com acentuação" {
		t.Fatalf("arquivo comum: %v", keys(got))
	}
	for k := range got {
		if strings.Contains(strings.ToLower(k), "/cache/") {
			t.Fatalf("a exclusão no formato do Windows não valeu: %s", k)
		}
	}
	// a cópia de sombra foi apagada e não ficou anotada
	if out, _ := powershell(context.Background(), "(Get-CimInstance Win32_ShadowCopy | Measure-Object).Count"); strings.TrimSpace(out) != "0" {
		t.Logf("cópias de sombra na máquina depois do backup: %s (podem ser de outros programas)", out)
	}

	// restauração no local original: some o arquivo e ele volta
	windows.CloseHandle(h)
	target := filepath.Join(dir, "docs", "relatório.txt")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(res.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	err = eachTar(t, f, func(hd *tar.Header, r *tar.Reader) {
		if hd.Name != rel+"/docs/relatório.txt" {
			return
		}
		wroot, wrel := splitWriteRoot("/", hd.Name)
		if ok, _, err := writeEntry(context.Background(), wroot, hd, r, wrel, hk.log); !ok || err != nil {
			t.Fatalf("restaurar no local original: %v %v", ok, err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "conteúdo com acentuação" {
		t.Fatalf("arquivo restaurado: %q %v", b, err)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func eachTar(t *testing.T, f *os.File, fn func(*tar.Header, *tar.Reader)) error {
	t.Helper()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		fn(h, tr)
	}
}
