package cli

import (
	"os"
	"testing"

	"oxi2ohip/internal/store"
)

// withStateDir runs the package's tests with the hotel records and locks (phase 32m) in a
// temporary folder, never the user's config folder.
func withStateDir(m *testing.M) int {
	dir, err := os.MkdirTemp("", "oxi2ohip-state-")
	if err != nil {
		panic(err)
	}
	os.Setenv(store.StateDirEnv, dir)
	defer os.RemoveAll(dir)
	return m.Run()
}

// ownStateDir gives one test its own hotel records: tests that post to a fake with a fixed
// host from stores of their own would otherwise meet another test's record.
func ownStateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(store.StateDirEnv, dir)
	return dir
}
