//go:build windows

package localcli

import (
	"os/exec"
	"syscall"
)

// createNoWindow keeps a console program (claude.exe, codex) started from the app's window
// from opening a console window of its own.
const createNoWindow = 0x08000000

func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
