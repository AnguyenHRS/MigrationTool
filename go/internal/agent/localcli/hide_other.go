//go:build !windows

package localcli

import "os/exec"

func hide(*exec.Cmd) {}
