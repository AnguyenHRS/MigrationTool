//go:build !windows

package ui

// keepAwake: the sleep and shutdown guard of a post is Windows only (keepawake_windows.go).
func keepAwake(func()) func() { return func() {} }
