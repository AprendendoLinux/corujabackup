//go:build windows

package agentcore

import (
	"errors"
	"io/fs"
	"syscall"

	"golang.org/x/sys/windows"
)

func sysOf(info fs.FileInfo) sysInfo {
	d, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return sysInfo{}
	}
	return sysInfo{CTime: d.CreationTime.Nanoseconds(), Nlink: 1, Have: true}
}

// processAlive diz se o processo pid ainda roda.
func processAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil {
		return true
	}
	const stillActive = 259
	return code == stillActive
}

// openForAll libera o que foi restaurado para todos (pedido na tela): no Windows, os Usuários autenticados ganham
// controle total na lista de acesso de root, herdada por tudo o que está dentro (o 777 do Linux não existe aqui).
func openForAll(root string) error {
	sid, err := windows.CreateWellKnownSid(windows.WinAuthenticatedUserSid)
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}}, old)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

const openForAllWhat = "os Usuários autenticados desta máquina ganharam controle total do que foi restaurado"

// makeFifo: o Windows não tem pipe (fifo) em disco; a restauração avisa e segue com o resto.
func makeFifo(string, uint32) error { return errors.New("o Windows não tem pipe (fifo) em disco") }
