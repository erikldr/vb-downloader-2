//go:build windows

package app

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// infoDisco devolve o espaço livre e o tipo da unidade da pasta.
func infoDisco(pasta string) (livre uint64, tipo string, err error) {
	raiz := filepath.VolumeName(pasta) + `\`
	p, err := windows.UTF16PtrFromString(raiz)
	if err != nil {
		return 0, "", err
	}
	switch windows.GetDriveType(p) {
	case windows.DRIVE_NO_ROOT_DIR, windows.DRIVE_UNKNOWN:
		return 0, "inexistente", nil
	case windows.DRIVE_REMOTE:
		tipo = "de rede"
	case windows.DRIVE_REMOVABLE:
		tipo = "removível"
	default:
		tipo = "local"
	}
	var total, totalLivre uint64
	err = windows.GetDiskFreeSpaceEx(p, &livre, &total, &totalLivre)
	return livre, tipo, err
}
