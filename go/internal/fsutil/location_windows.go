//go:build windows

package fsutil

import (
	"strings"

	"golang.org/x/sys/windows"
)

// isNetwork: a UNC path, or a path on a drive Windows reports as remote (a mapped share).
func isNetwork(abs string) bool {
	if strings.HasPrefix(abs, `\\?\UNC\`) {
		return true
	}
	if strings.HasPrefix(abs, `\\`) && !strings.HasPrefix(abs, `\\?\`) && !strings.HasPrefix(abs, `\\.\`) {
		return true
	}
	vol := strings.TrimPrefix(abs, `\\?\`)
	if len(vol) < 2 || vol[1] != ':' {
		return false
	}
	root, err := windows.UTF16PtrFromString(vol[:2] + `\`)
	if err != nil {
		return false
	}
	return windows.GetDriveType(root) == windows.DRIVE_REMOTE
}
