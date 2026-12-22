//go:build !windows

package diskspace

import "syscall"

func of(p string) (Usage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return Usage{}, err
	}
	const stReadOnly = 0x1
	bs := int64(st.Bsize)
	return Usage{Total: int64(st.Blocks) * bs, Free: int64(st.Bavail) * bs, Used: int64(st.Blocks-st.Bfree) * bs, ReadOnly: uint64(st.Flags)&stReadOnly != 0}, nil
}
