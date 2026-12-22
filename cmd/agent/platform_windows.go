//go:build windows

package main

// O agente no Windows (0.0.91) roda como serviço ("CorujaBackupAgente", Sistema Local), instalado pelo instalador .exe.
// Tudo fica em %ProgramData%\Coruja Backup\Agente: a configuração (coruja-agent.conf, com TOKEN e PORTA, como no
// pacote .deb/.rpm), os dados (dados\), os backups locais (backups\) e o log (logs\coruja-agent.log). A pasta só é
// acessível pelo Sistema e pelos Administradores (ela guarda a credencial do agente e as senhas dos jobs).
//
// Comandos usados pelo instalador (como administrador):
//
//	coruja-agent servico instalar|remover|iniciar|parar
//	coruja-agent firewall liberar <porta> [origens]   (regra de entrada no Firewall do Windows; sem origens = qualquer uma)
//	coruja-agent firewall remover
//	coruja-agent configurar [token] [porta]   (grava TOKEN e PORTA no coruja-agent.conf; vazio = mantém)
//	coruja-agent validar-token <token>        (sai com 3 se o token não tiver o formato do painel)

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // o Windows não traz a base de fusos do Go: sem ela, o fuso do job (America/Sao_Paulo) virava UTC
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/enroll"
	"github.com/AprendendoLinux/corujabackup/internal/version"
)

// IsWindowsAgent diz se este é o agente para Windows.
const IsWindowsAgent = true

const (
	serviceName    = "CorujaBackupAgente"
	serviceDisplay = "Coruja Backup - Agente"
	firewallRule   = "Coruja Backup - Agente"
)

var (
	agentHome         = filepath.Join(programData(), "Coruja Backup", "Agente")
	platformConfig    = filepath.Join(agentHome, "coruja-agent.conf")
	platformDataDir   = filepath.Join(agentHome, "dados")
	platformBackupDir = filepath.Join(agentHome, "backups")
	platformLogFile   = filepath.Join(agentHome, "logs", "coruja-agent.log")
)

func programData() string {
	if p := os.Getenv("ProgramData"); p != "" {
		return p
	}
	return `C:\ProgramData`
}

// ------------------------------------------------------------------------------------------------------------ log

// rotating grava o log num arquivo de até 10 MiB, guardando o anterior como .1 (serviço não tem console).
type rotating struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

const maxLog = 10 << 20

func (r *rotating) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil || r.size+int64(len(p)) > maxLog {
		if r.f != nil {
			r.f.Close()
			_ = os.Remove(r.path + ".1")
			_ = os.Rename(r.path, r.path+".1")
		}
		_ = os.MkdirAll(filepath.Dir(r.path), 0o700)
		f, err := os.OpenFile(r.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return len(p), nil // sem log em arquivo não para o agente
		}
		st, _ := f.Stat()
		r.f, r.size = f, 0
		if st != nil {
			r.size = st.Size()
		}
		if r.size == 0 { // marca de UTF-8: o Bloco de Notas e o PowerShell 5 mostram os acentos certos
			n, _ := f.Write([]byte{0xEF, 0xBB, 0xBF})
			r.size = int64(n)
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func logOutput() io.Writer {
	if isService() {
		return &rotating{path: platformLogFile}
	}
	return io.MultiWriter(os.Stdout, &rotating{path: platformLogFile})
}

func isService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// ---------------------------------------------------------------------------------------------------------- serviço

type service struct {
	run func(context.Context, context.CancelFunc) int
}

func (s *service) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- s.run(ctx, cancel) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				st <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending, WaitHint: 30000}
				cancel()
				select {
				case <-done:
				case <-time.After(25 * time.Second):
				}
				return false, 0
			}
		case code := <-done:
			cancel()
			if code != 0 {
				return true, uint32(code) // saída com erro: o Windows reinicia o serviço (ações de recuperação)
			}
			return false, 0
		}
	}
}

func runAsService(run func(context.Context, context.CancelFunc) int) (bool, int) {
	if !isService() {
		return false, 0
	}
	go func() { time.Sleep(3 * time.Second); launchTray(nil) }() // o ícone volta sozinho depois de uma atualização
	if err := svc.Run(serviceName, &service{run: run}); err != nil {
		return true, 1
	}
	return true, 0
}

// ---------------------------------------------------------------------------------------------------------- comandos

func platformCommand(args []string) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	var err error
	switch strings.ToLower(args[0]) {
	case "servico", "serviço":
		if len(args) < 2 {
			err = errors.New("use: coruja-agent servico instalar|remover|iniciar|parar|reiniciar")
			break
		}
		switch strings.ToLower(args[1]) {
		case "instalar":
			err = installService()
		case "remover":
			err = removeService()
		case "iniciar":
			err = startService()
		case "parar":
			err = stopService()
		case "reiniciar":
			if err = stopService(); err == nil {
				err = startService()
			}
		default:
			err = errors.New("use: coruja-agent servico instalar|remover|iniciar|parar|reiniciar")
		}
	case "firewall":
		switch {
		case len(args) >= 3 && strings.EqualFold(args[1], "liberar"):
			ip := ""
			if len(args) >= 4 {
				ip = args[3]
			}
			err = firewallAllow(args[2], ip)
		case len(args) >= 2 && strings.EqualFold(args[1], "remover"):
			err = firewallRemove()
		default:
			err = errors.New("use: coruja-agent firewall liberar <porta> [origens] | firewall remover")
		}
	case "configurar":
		tok, port := "", ""
		if len(args) > 1 {
			tok = strings.TrimSpace(args[1])
		}
		if len(args) > 2 {
			port = strings.TrimSpace(args[2])
		}
		err = writeConfig(platformConfig, tok, port)
	case "validar-token":
		if len(args) < 2 {
			err = errors.New("use: coruja-agent validar-token <token>")
			break
		}
		if _, perr := enroll.Parse(args[1]); perr != nil {
			fmt.Fprintln(os.Stderr, "o token não tem o formato do gerado no painel (cb1....): copie de novo em Agentes › Novo agente")
			return true, 3
		}
	default:
		return false, 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		return true, 1
	}
	return true, 0
}

const configTemplate = `# Configuração do agente do Coruja Backup (Windows).
# Depois de editar a porta, reinicie o serviço "Coruja Backup - Agente" (services.msc).

# Token de matrícula: gerado no painel, em Agentes › Novo agente (uso único). O agente relê este arquivo a cada
# conexão do Server: sem matrícula, usa o token assim que ele aparecer; já matriculado, guarda a própria credencial em
# dados\ e só usa um token NOVO para se matricular de novo sozinho. Basta trocar o token aqui; não precisa reiniciar.
TOKEN=

# Porta em que o agente espera a conexão do Server (a mesma cadastrada no painel). O instalador libera essa porta no
# Firewall do Windows (regra "Coruja Backup - Agente"), para qualquer origem.
PORTA=23847

# ---------------------------------------------------------------- opções avançadas (mesmos nomes das variáveis)
# Cópia de sombra (VSS) das unidades durante o backup, para ler arquivos abertos: 0 desliga.
#CORUJA_VSS=1
# Restrições (separe por vírgula; caminhos como C:\Dados):
#   CORUJA_ALLOWED_PATHS: só estas pastas podem entrar em backups e restaurações.
#   CORUJA_BACKUP_ROOTS: só dentro destas pastas o painel pode escolher a pasta do backup local.
#CORUJA_ALLOWED_PATHS=
#CORUJA_BACKUP_ROOTS=
`

// writeConfig grava o token e a porta no arquivo de configuração, mantendo o resto (cria a partir do modelo).
func writeConfig(path, tok, port string) error {
	if tok != "" {
		if _, err := enroll.Parse(tok); err != nil {
			return errors.New("o token não tem o formato do gerado no painel (cb1....): copie de novo em Agentes › Novo agente")
		}
	}
	if port != "" {
		if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
			return fmt.Errorf("porta inválida: %q (use um número de 1 a 65535)", port)
		}
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		b, err = []byte(strings.ReplaceAll(configTemplate, "\n", "\r\n")), nil
	}
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	set := func(key, val string) {
		if val == "" {
			return
		}
		for i, l := range lines {
			if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.EqualFold(strings.TrimSpace(k), key) {
				lines[i] = key + "=" + val
				return
			}
		}
		lines = append(lines, key+"="+val)
	}
	set("TOKEN", tok)
	set("PORTA", port)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	secureDataDir(platformDataDir, platformBackupDir, nil)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\r\n")), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func installService() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("não foi possível falar com o gerenciador de serviços (rode como administrador): %w", err)
	}
	defer m.Disconnect()
	if s, err := m.OpenService(serviceName); err == nil { // já existe: atualiza o caminho do executável
		defer s.Close()
		cfg, err := s.Config()
		if err != nil {
			return err
		}
		cfg.BinaryPathName = `"` + exe + `"`
		cfg.StartType = mgr.StartAutomatic
		if err := s.UpdateConfig(cfg); err != nil {
			return err
		}
		return setRecovery(s)
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{DisplayName: serviceDisplay, StartType: mgr.StartAutomatic,
		Description: "Faz os backups desta máquina para o Coruja Backup. O Server conecta neste agente pela porta configurada."})
	if err != nil {
		return fmt.Errorf("não foi possível criar o serviço: %w", err)
	}
	defer s.Close()
	for _, d := range []string{agentHome, platformDataDir, platformBackupDir, filepath.Dir(platformLogFile)} {
		_ = os.MkdirAll(d, 0o700)
	}
	secureDataDir(platformDataDir, platformBackupDir, nil)
	return setRecovery(s)
}

// setRecovery: se o agente cair, o Windows o sobe de novo (5 s, 30 s e, daí em diante, 60 s).
func setRecovery(s *mgr.Service) error {
	acts := []mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}, {Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second}}
	if err := s.SetRecoveryActions(acts, 86400); err != nil {
		return err
	}
	return s.SetRecoveryActionsOnNonCrashFailures(true)
}

func withService(f func(*mgr.Service) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("não foi possível falar com o gerenciador de serviços (rode como administrador): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("o serviço %s não está instalado", serviceName)
	}
	defer s.Close()
	return f(s)
}

func startService() error {
	return withService(func(s *mgr.Service) error {
		if st, err := s.Query(); err == nil && st.State == svc.Running {
			return nil
		}
		return s.Start()
	})
}

func stopService() error {
	return withService(func(s *mgr.Service) error {
		st, err := s.Control(svc.Stop)
		if err != nil {
			if q, qerr := s.Query(); qerr == nil && q.State == svc.Stopped {
				return nil
			}
			return err
		}
		for i := 0; i < 60 && st.State != svc.Stopped; i++ {
			time.Sleep(500 * time.Millisecond)
			if st, err = s.Query(); err != nil {
				return err
			}
		}
		return nil
	})
}

func removeService() error {
	err := withService(func(s *mgr.Service) error {
		_, _ = s.Control(svc.Stop)
		for i := 0; i < 60; i++ {
			if q, err := s.Query(); err != nil || q.State == svc.Stopped {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		return s.Delete()
	})
	if err != nil && strings.Contains(err.Error(), "não está instalado") {
		return nil
	}
	return err
}

// firewallAllow cria (ou recria) a regra de entrada da porta do agente, para qualquer origem (o padrão do instalador) ou
// só para as origens informadas (IPs ou redes, separados por vírgula).
func firewallAllow(port, ip string) error {
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("porta inválida: %q", port)
	}
	remote := "any"
	if ip = strings.TrimSpace(ip); ip != "" {
		for _, x := range strings.Split(ip, ",") {
			x = strings.TrimSpace(x)
			if net.ParseIP(x) == nil {
				if _, _, err := net.ParseCIDR(x); err != nil {
					return fmt.Errorf("origem inválida: %q (use IPs ou redes, como 192.0.2.10 ou 10.0.0.0/24)", x)
				}
			}
		}
		remote = strings.ReplaceAll(ip, " ", "")
	}
	_ = firewallRemove()
	out, err := exec.Command("netsh", "advfirewall", "firewall", "add", "rule", "name="+firewallRule, "dir=in", "action=allow",
		"protocol=TCP", "localport="+strconv.Itoa(p), "remoteip="+remote, "profile=any").CombinedOutput()
	if err != nil {
		return fmt.Errorf("netsh: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func firewallRemove() error {
	out, err := exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+firewallRule).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "No rules") && !strings.Contains(string(out), "Nenhuma regra") {
		return fmt.Errorf("netsh: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ------------------------------------------------------------------------------------------------------ permissões

// secureDataDir deixa a pasta do agente (configuração, dados, backups e log) só para o Sistema e os Administradores,
// sem herdar as permissões de %ProgramData% (onde qualquer usuário lê).
func secureDataDir(dataDir, backupDir string, log *slog.Logger) {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return
	}
	for _, d := range []string{agentHome, dataDir, backupDir} {
		if d == "" {
			continue
		}
		if d != agentHome && strings.HasPrefix(strings.ToLower(d), strings.ToLower(agentHome)+`\`) {
			continue // herda da pasta do agente
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			continue
		}
		err := windows.SetNamedSecurityInfo(d, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
		if err != nil && log != nil {
			log.Warn("não foi possível restringir as permissões da pasta do agente", "pasta", d, "erro", err.Error())
		}
	}
}

// ---------------------------------------------------------------------------------------------------- estado (bandeja)

// statusDir guarda o estado do agente para o ícone da bandeja (coruja-bandeja.exe), que roda na sessão de cada usuário:
// diferente da pasta do agente, todos os usuários podem ler (não há segredo ali, só o estado).
var statusDir = filepath.Join(programData(), "Coruja Backup", "Estado")

// StatusFile é o arquivo lido pelo ícone da bandeja.
type StatusFile struct {
	agentcore.Status
	Version string    `json:"versao"`
	Port    string    `json:"porta"`
	Updated time.Time `json:"atualizado"`
	Stopped bool      `json:"encerrado,omitempty"` // o serviço parou de propósito
}

func publishStatus(ctx context.Context, core *agentcore.Core, listen string) {
	if !isService() {
		return // só o serviço fala com o ícone: um agente rodado à mão (testes) não mexe no estado dele
	}
	_ = os.MkdirAll(statusDir, 0o755)
	if sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FR;;;BU)"); err == nil {
		if dacl, _, err := sd.DACL(); err == nil {
			_ = windows.SetNamedSecurityInfo(statusDir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
		}
	}
	_, port, _ := net.SplitHostPort(listen)
	write := func(stopped bool) {
		b, err := json.Marshal(StatusFile{Status: core.Status(), Version: version.Version, Port: port, Updated: time.Now(), Stopped: stopped})
		if err != nil {
			return
		}
		p := filepath.Join(statusDir, "agente.json")
		if os.WriteFile(p+".tmp", b, 0o644) == nil {
			_ = os.Rename(p+".tmp", p)
		}
	}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		write(false)
		select {
		case <-ctx.Done():
			write(true)
			return
		case <-t.C:
		}
	}
}

// launchTray abre o ícone da bandeja na sessão de cada usuário logado quando o serviço inicia: depois de uma
// atualização (que fecha o ícone para trocar o executável), ele volta sozinho, sem esperar o próximo login. O ícone
// é aberto como o próprio usuário (sem privilégios); se já estiver aberto, a nova cópia sai sozinha.
func launchTray(log *slog.Logger) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	tray := filepath.Join(filepath.Dir(exe), "coruja-bandeja.exe")
	if _, err := os.Stat(tray); err != nil {
		return
	}
	var info *windows.WTS_SESSION_INFO
	var n uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &info, &n); err != nil {
		return
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(info)))
	for _, s := range unsafe.Slice(info, n) {
		if s.State != windows.WTSActive {
			continue
		}
		var tok windows.Token
		if err := windows.WTSQueryUserToken(s.SessionID, &tok); err != nil {
			continue
		}
		var env *uint16
		_ = windows.CreateEnvironmentBlock(&env, tok, false)
		desk, _ := windows.UTF16PtrFromString(`winsta0\default`)
		cmd, _ := windows.UTF16PtrFromString(`"` + tray + `"`)
		si := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Desktop: desk}
		var pi windows.ProcessInformation
		err := windows.CreateProcessAsUser(tok, nil, cmd, nil, nil, false, windows.CREATE_UNICODE_ENVIRONMENT, env, nil, &si, &pi)
		if err == nil {
			windows.CloseHandle(pi.Thread)
			windows.CloseHandle(pi.Process)
		} else if log != nil {
			log.Warn("não foi possível abrir o ícone da bandeja na sessão do usuário", "sessão", s.SessionID, "erro", err.Error())
		}
		if env != nil {
			_ = windows.DestroyEnvironmentBlock(env)
		}
		tok.Close()
	}
}
