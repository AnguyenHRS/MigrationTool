//go:build !windows

package license

import (
	"errors"
	"os"
)

// machineID: the systemd/dbus machine ID (the tool runs on Windows; this keeps other builds working).
func machineID() (string, error) {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if b, err := os.ReadFile(p); err == nil {
			return string(b), nil
		}
	}
	return "", errors.New("this PC has no machine ID")
}
