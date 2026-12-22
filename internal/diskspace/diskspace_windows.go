//go:build windows

package diskspace

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func of(p string) (Usage, error) {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return Usage{}, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &avail, &total, &free); err != nil {
		return Usage{}, err
	}
	u := Usage{Total: int64(total), Free: int64(avail), Used: int64(total - free)}
	// somente leitura: pela unidade (C:\) ou pelo compartilhamento (\\servidor\pasta\)
	if vol := filepath.VolumeName(p); vol != "" {
		if r, err := windows.UTF16PtrFromString(vol + `\`); err == nil {
			var flags uint32
			if windows.GetVolumeInformation(r, nil, 0, nil, nil, &flags, nil, 0) == nil {
				u.ReadOnly = flags&windows.FILE_READ_ONLY_VOLUME != 0
			}
		}
	}
	return u, nil
}
