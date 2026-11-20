package ui

import (
	"os"
	"testing"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/license"
)

// TestMain opens the licence gate (phase 30a) for the UI tests, which run CLI commands
// without a licence file.
func TestMain(m *testing.M) {
	cli.LicenceGate = func(string) (license.Status, func(), error) { return license.Status{}, func() {}, nil }
	os.Exit(m.Run())
}
