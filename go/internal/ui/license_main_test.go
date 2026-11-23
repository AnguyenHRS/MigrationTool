package ui

import (
	"os"
	"testing"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/license"
	"oxi2ohip/internal/store"
)

// TestMain opens the licence gate (phase 30a) for the UI tests, which run CLI commands
// without a licence file.
func TestMain(m *testing.M) {
	cli.LicenceGate = func(string) (license.Status, func(), error) { return license.Status{}, func() {}, nil }
	// The hotel records and locks (phase 32m) go to a temporary folder, never the user's.
	dir, err := os.MkdirTemp("", "oxi2ohip-state-")
	if err != nil {
		panic(err)
	}
	os.Setenv(store.StateDirEnv, dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
