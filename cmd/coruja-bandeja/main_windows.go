//go:build windows

// Command coruja-bandeja é o ícone do agente do Coruja Backup na bandeja do Windows, perto do relógio (0.0.91).
//
// Roda na sessão de cada usuário (o instalador o põe para abrir no login) e mostra o estado do serviço do agente, que
// grava o retrato dele em %ProgramData%\Coruja Backup\Estado\agente.json a cada 3 segundos:
//
//	verde     conectado ao Server, sem nada rodando
//	azul      backup ou restauração em andamento
//	amarelo   rodando, esperando o Server conectar
//	vermelho  serviço parado (ou sem dar sinal)
//
// O menu mostra o estado e abre o log e a pasta do agente, reinicia o serviço (pede a confirmação de administrador do
// Windows) e abre o guia de uso. Fechar o ícone não para o agente: o serviço segue rodando.
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

var (
	//go:embed icones/verde.ico
	iconGreen []byte
	//go:embed icones/azul.ico
	iconBlue []byte
	//go:embed icones/amarelo.ico
	iconYellow []byte
	//go:embed icones/vermelho.ico
	iconRed []byte
)

const (
	serviceName = "CorujaBackupAgente"
	guide       = "https://corujabackup.com.br/guia#agentes"
)

func programData() string {
	if p := os.Getenv("ProgramData"); p != "" {
		return p
	}
	return `C:\ProgramData`
}

var (
	agentHome  = filepath.Join(programData(), "Coruja Backup", "Agente")
	statusFile = filepath.Join(programData(), "Coruja Backup", "Estado", "agente.json")
)

type status struct {
	Connected bool      `json:"conectado"`
	Since     time.Time `json:"desde"`
	Backups   []string  `json:"backups"`
	Actions   int       `json:"restauracoes"`
	Version   string    `json:"versao"`
	Port      string    `json:"porta"`
	Updated   time.Time `json:"atualizado"`
	Stopped   bool      `json:"encerrado"`
}

// serviceState consulta o serviço (qualquer usuário pode consultar o estado de um serviço).
func serviceState() (svc.State, bool) {
	h0, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT) // só leitura: vale para qualquer usuário
	if err != nil {
		return 0, false
	}
	m := &mgr.Mgr{Handle: h0}
	defer m.Disconnect()
	name, _ := windows.UTF16PtrFromString(serviceName)
	h, err := windows.OpenService(m.Handle, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, false
	}
	s := &mgr.Service{Name: serviceName, Handle: h}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return 0, false
	}
	return st.State, true
}

func readStatus() (status, bool) {
	var st status
	b, err := os.ReadFile(statusFile)
	if err != nil || json.Unmarshal(b, &st) != nil {
		return st, false
	}
	return st, true
}

func since(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "agora há pouco"
	case d < time.Hour:
		return fmt.Sprintf("há %d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("há %d h", int(d.Hours()))
	}
	return "desde " + t.Format("02/01 15:04")
}

// look decide o ícone e os textos a partir do serviço e do retrato.
func look() (icon []byte, tip, line1, line2 string, running bool) {
	state, installed := serviceState()
	st, ok := readStatus()
	switch {
	case !installed:
		return iconRed, "Coruja Backup: agente não instalado", "Agente não instalado", "Reinstale o agente do Coruja Backup", false
	case state == svc.StartPending:
		return iconYellow, "Coruja Backup: agente iniciando…", "Agente iniciando…", "", false
	case state != svc.Running:
		return iconRed, "Coruja Backup: agente parado", "● Agente parado", "Os backups desta máquina não rodam", false
	case !ok || time.Since(st.Updated) > 20*time.Second:
		return iconYellow, "Coruja Backup: agente sem dar sinal", "● Agente rodando, sem dar sinal", "Veja o log do agente", true
	}
	ver := ""
	if st.Version != "" {
		ver = " · versão " + st.Version
	}
	if len(st.Backups) > 0 || st.Actions > 0 {
		what := ""
		switch {
		case len(st.Backups) == 1:
			what = "Backup em andamento: " + st.Backups[0]
		case len(st.Backups) > 1:
			what = fmt.Sprintf("%d backups em andamento: %s", len(st.Backups), strings.Join(st.Backups, ", "))
		default:
			what = "Restauração em andamento"
		}
		if len(st.Backups) > 0 && st.Actions > 0 {
			what += " (e uma restauração)"
		}
		tip := "Coruja Backup: " + what
		if len(tip) > 120 {
			tip = tip[:117] + "…"
		}
		conn := "Conectado ao Server"
		if !st.Connected {
			conn = "Sem conexão com o Server (o resultado vai quando ele voltar)"
		}
		return iconBlue, tip, "● " + what, conn + ver, true
	}
	if st.Connected {
		return iconGreen, "Coruja Backup: agente conectado ao Server", "● Conectado ao Server " + since(st.Since), "Nenhum backup rodando agora" + ver, true
	}
	return iconYellow, "Coruja Backup: aguardando o Server", "● Aguardando o Server conectar", "Porta " + st.Port + ver, true
}

// elevated roda o próprio agente como administrador (o Windows pede a confirmação).
func elevated(exe, args string) {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	params, _ := windows.UTF16PtrFromString(args)
	_ = windows.ShellExecute(0, verb, file, params, nil, windows.SW_HIDE)
}

func open(target string) {
	verb, _ := windows.UTF16PtrFromString("open")
	file, _ := windows.UTF16PtrFromString(target)
	_ = windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

// openAsAdmin abre um arquivo ou pasta do agente (só administradores leem) pedindo a confirmação do Windows.
func openAsAdmin(app, target string) {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(app)
	params, _ := windows.UTF16PtrFromString(`"` + target + `"`)
	_ = windows.ShellExecute(0, verb, file, params, nil, windows.SW_SHOWNORMAL)
}

func onReady() {
	exe, _ := os.Executable()
	agent := filepath.Join(filepath.Dir(exe), "coruja-agent.exe")

	systray.SetTitle("Coruja Backup")
	title := systray.AddMenuItem("Coruja Backup · Agente", "")
	title.Disable()
	l1 := systray.AddMenuItem("…", "")
	l1.Disable()
	l2 := systray.AddMenuItem("", "")
	l2.Disable()
	systray.AddSeparator()
	mLog := systray.AddMenuItem("Abrir o log do agente", "Abre o log (pede a confirmação de administrador)")
	mDir := systray.AddMenuItem("Abrir a pasta do agente", "Configuração, backups locais e log (pede a confirmação de administrador)")
	mRestart := systray.AddMenuItem("Reiniciar o agente", "Reinicia o serviço (pede a confirmação de administrador)")
	mStart := systray.AddMenuItem("Iniciar o agente", "Inicia o serviço (pede a confirmação de administrador)")
	systray.AddSeparator()
	mGuide := systray.AddMenuItem("Guia de uso", guide)
	mQuit := systray.AddMenuItem("Fechar este ícone", "O agente continua rodando; o ícone volta no próximo login")

	var lastIcon []byte
	refresh := func() {
		icon, tip, a, b, running := look()
		if len(lastIcon) == 0 || &icon[0] != &lastIcon[0] { // troca o ícone só quando o estado muda
			systray.SetIcon(icon)
			lastIcon = icon
		}
		systray.SetTooltip(tip)
		l1.SetTitle(a)
		if b == "" {
			l2.Hide()
		} else {
			l2.SetTitle(b)
			l2.Show()
		}
		if running {
			mRestart.Show()
			mStart.Hide()
		} else {
			mRestart.Hide()
			mStart.Show()
		}
	}
	refresh()
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				refresh()
			case <-mLog.ClickedCh:
				openAsAdmin("notepad.exe", filepath.Join(agentHome, "logs", "coruja-agent.log"))
			case <-mDir.ClickedCh:
				openAsAdmin("explorer.exe", agentHome)
			case <-mRestart.ClickedCh:
				elevated(agent, "servico reiniciar")
			case <-mStart.ClickedCh:
				elevated(agent, "servico iniciar")
			case <-mGuide.ClickedCh:
				open(guide)
			case <-mQuit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

func main() {
	// um ícone só por sessão
	name, _ := windows.UTF16PtrFromString(`Local\CorujaBackupBandeja`)
	h, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		return
	}
	defer windows.CloseHandle(h)
	systray.Run(onReady, func() {})
}
