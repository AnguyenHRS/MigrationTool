package ui

import "golang.org/x/sys/windows"

// InstanceRunning tells whether a window with that single-instance lock ID is open: Wails v2
// holds a named mutex "<id>sim" while it runs (wails internal/frontend/desktop/windows,
// single_instance.go). Starting a second process just to find out would open a window when none
// is running.
func InstanceRunning(lockID string) bool {
	name, err := windows.UTF16PtrFromString(lockID + "sim")
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}
