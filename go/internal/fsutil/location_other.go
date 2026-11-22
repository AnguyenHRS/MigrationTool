//go:build !windows

package fsutil

// isNetwork: network mounts are not detected outside Windows; the sync-folder names still are.
func isNetwork(string) bool { return false }
