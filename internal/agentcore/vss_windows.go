//go:build windows

package agentcore

// Cópias de sombra (VSS) no Windows (0.0.91): no início de um backup de arquivos, o agente cria uma cópia de sombra de
// cada unidade das origens e lê tudo dela, como uma foto daquele instante. Assim, arquivos abertos (o .pst do Outlook,
// planilhas, bancos de aplicativos) entram inteiros e coerentes, sem o "arquivo em uso por outro processo". No fim
// (bem ou mal), as cópias são apagadas. Elas são criadas pelo WMI (Win32_ShadowCopy.Create, via PowerShell), que existe
// no Windows 10/11 e no Windows Server. Sem cópia de sombra (serviço VSS parado, unidade FAT, sem espaço para a cópia),
// o backup segue lendo direto do disco, com aviso: um arquivo em uso fica de fora, com o motivo no log.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// shadowsFile, na pasta de dados, guarda as cópias criadas e ainda não apagadas: se o agente cair no meio de um
// backup, elas são apagadas quando ele voltar.
const shadowsFile = "sombras.txt"

var shadowsMu sync.Mutex

var (
	shadowIDRE  = regexp.MustCompile(`^\{[0-9A-Fa-f-]{36}\}$`)
	shadowDevRE = regexp.MustCompile(`^\\\\\?\\GLOBALROOT\\Device\\HarddiskVolumeShadowCopy[0-9]+$`)
)

// motivos do Win32_ShadowCopy.Create (ReturnValue)
var shadowErrors = map[string]string{
	"1": "acesso negado (o agente precisa rodar como Sistema Local ou administrador)", "2": "parâmetro inválido",
	"3": "unidade não encontrada", "4": "unidade sem suporte a cópia de sombra (só NTFS e ReFS têm)",
	"5": "contexto não suportado", "6": "espaço insuficiente para a cópia de sombra",
	"7": "unidade ocupada", "8": "limite de cópias de sombra da unidade atingido",
	"9": "outra cópia de sombra está sendo criada agora", "10": "o provedor de cópias de sombra recusou o pedido",
	"11": "provedor de cópias de sombra não registrado", "12": "falha no provedor de cópias de sombra (veja o Visualizador de Eventos)",
}

func powershell(ctx context.Context, script string) (string, error) {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// createShadow cria a cópia de sombra da unidade (ex.: "C") e devolve o ID e o dispositivo dela.
func createShadow(ctx context.Context, drive string) (id, device string, err error) {
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$r = Invoke-CimMethod -ClassName Win32_ShadowCopy -MethodName Create -Arguments @{Volume='%s:\'; Context='ClientAccessible'}
if ($r.ReturnValue -ne 0) { Write-Output ("ERRO " + $r.ReturnValue); exit 3 }
$s = Get-CimInstance -ClassName Win32_ShadowCopy -Filter ("ID='" + $r.ShadowID + "'")
Write-Output ($r.ShadowID + "|" + $s.DeviceObject)`, drive)
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, err := powershell(cctx, script)
	last := out
	if i := strings.LastIndex(out, "\n"); i >= 0 {
		last = strings.TrimSpace(out[i+1:])
	}
	if code, ok := strings.CutPrefix(last, "ERRO "); ok {
		why := shadowErrors[strings.TrimSpace(code)]
		if why == "" {
			why = "código " + code
		}
		return "", "", fmt.Errorf("%s", why)
	}
	if err != nil {
		return "", "", fmt.Errorf("%v: %s", err, firstLine(out))
	}
	id, device, _ = strings.Cut(last, "|")
	if !shadowIDRE.MatchString(id) || !shadowDevRE.MatchString(device) {
		return "", "", fmt.Errorf("resposta inesperada do Windows: %s", firstLine(out))
	}
	return id, device, nil
}

// deleteShadow apaga a cópia de sombra pelo ID.
func deleteShadow(ctx context.Context, id string) error {
	if !shadowIDRE.MatchString(id) {
		return fmt.Errorf("ID inválido: %q", id)
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := powershell(cctx, fmt.Sprintf(`$ErrorActionPreference='Stop'
Get-CimInstance -ClassName Win32_ShadowCopy -Filter "ID='%s'" | Remove-CimInstance`, id))
	if err != nil {
		return fmt.Errorf("%v: %s", err, firstLine(out))
	}
	return nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 300 {
		s = s[:300]
	}
	return strings.TrimSpace(s)
}

// rememberShadow / forgetShadow mantêm shadowsFile em dia.
func rememberShadow(dir, id string) {
	shadowsMu.Lock()
	defer shadowsMu.Unlock()
	f, err := os.OpenFile(filepath.Join(dir, shadowsFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, id)
		f.Close()
	}
}

func forgetShadow(dir, id string) {
	shadowsMu.Lock()
	defer shadowsMu.Unlock()
	p := filepath.Join(dir, shadowsFile)
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var keep []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && l != id {
			keep = append(keep, l)
		}
	}
	if len(keep) == 0 {
		_ = os.Remove(p)
		return
	}
	_ = os.WriteFile(p, []byte(strings.Join(keep, "\n")+"\n"), 0o600)
}

// CleanupShadows apaga as cópias de sombra deixadas por um agente que caiu no meio de um backup.
func CleanupShadows(dir string, log *slog.Logger) {
	b, err := os.ReadFile(filepath.Join(dir, shadowsFile))
	if err != nil {
		return
	}
	for _, id := range strings.Fields(string(b)) {
		if err := deleteShadow(context.Background(), id); err != nil {
			log.Warn("não foi possível apagar a cópia de sombra deixada por uma execução anterior", "id", id, "erro", err.Error())
		} else {
			log.Info("cópia de sombra deixada por uma execução anterior apagada", "id", id)
		}
		forgetShadow(dir, id)
	}
}

// sourceBase cria as cópias de sombra das unidades das origens e devolve a base de leitura ("vss:<id>") e a função que
// as apaga. Sem nenhuma cópia, devolve a máquina ("/"), e o backup lê direto do disco.
func (c *Core) sourceBase(ctx context.Context, paths []string, h Hooks) (string, func()) {
	base := c.cfg.HostRoot
	if os.Getenv("CORUJA_VSS") == "0" { // desligada no arquivo de configuração
		h.log("info", "cópia de sombra (VSS) desligada (CORUJA_VSS=0): os arquivos são lidos direto do disco, e os que estiverem em uso ficam de fora")
		return base, func() {}
	}
	seen := map[string]bool{}
	var drives []string
	for _, p := range paths {
		if d, _, ok := driveOf(p); ok && !seen[d] {
			seen[d] = true
			drives = append(drives, d)
		}
	}
	devs := map[string]string{}
	var ids []string
	dataDir := ""
	if c.st != nil {
		dataDir = c.st.dir
	}
	for _, d := range drives {
		t0 := time.Now()
		id, dev, err := createShadow(ctx, d)
		if err != nil {
			h.log("warn", "não foi possível criar a cópia de sombra (VSS) da unidade %s: (%v): os arquivos dela são lidos direto do disco, e os que estiverem em uso ficam de fora", d+":", err)
			continue
		}
		if dataDir != "" {
			rememberShadow(dataDir, id)
		}
		ids = append(ids, id)
		devs[d] = dev
		h.log("info", "cópia de sombra (VSS) da unidade %s criada em %s: os arquivos são lidos dela, como estavam neste instante (inclusive os que estão abertos)", d+":", time.Since(t0).Round(100*time.Millisecond))
	}
	if len(ids) == 0 {
		return base, func() {}
	}
	var rb [8]byte
	_, _ = rand.Read(rb[:])
	key := hex.EncodeToString(rb[:])
	shadowSets.Store(key, devs)
	return shadowPrefix + key, func() {
		shadowSets.Delete(key)
		for _, id := range ids {
			if err := deleteShadow(context.Background(), id); err != nil {
				h.log("warn", "não foi possível apagar a cópia de sombra %s: %v (ela será apagada quando o agente reiniciar)", id, err)
				continue
			}
			if dataDir != "" {
				forgetShadow(dataDir, id)
			}
		}
		h.log("info", "cópia(s) de sombra apagada(s)")
	}
}
