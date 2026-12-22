//go:build !windows

package agentcore

import (
	"errors"
	"io/fs"
	"syscall"
	"time"
)

func sysOf(info fs.FileInfo) sysInfo {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return sysInfo{}
	}
	return sysInfo{Uid: int(st.Uid), Gid: int(st.Gid), Ino: st.Ino, Dev: uint64(st.Dev), Nlink: uint64(st.Nlink),
		CTime: time.Unix(int64(st.Ctim.Sec), int64(st.Ctim.Nsec)).UnixNano(), Owner: true, Have: true}
}

// processAlive diz se o processo pid existe (EPERM: existe, de outro usuário).
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// openForAll libera o que foi restaurado para todos (pedido na tela): no Linux, 777 em tudo.
func openForAll(root string) error { return openTree(root) }

const openForAllWhat = "o que foi restaurado ficou com 777 (leitura, gravação e execução para todos)"

// makeFifo recria um pipe (fifo) na restauração.
func makeFifo(p string, mode uint32) error { return syscall.Mkfifo(p, mode) }
