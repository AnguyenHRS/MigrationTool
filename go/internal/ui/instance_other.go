//go:build !windows

package ui

// InstanceRunning is not known outside Windows (the app is built for Windows only): a window is
// taken to be open, so a handover always signals it.
func InstanceRunning(lockID string) bool { return true }
