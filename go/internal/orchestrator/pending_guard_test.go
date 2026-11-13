package orchestrator

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoWaitingWarning (phase 23a): no message that says the record or a step waits is
// raised as a warning in internal/orchestrator, internal/utility or internal/preflight
// (validate); it is pending. A new
// waiting message added as a warning fails here, so no case is left behind.
func TestNoWaitingWarning(t *testing.T) {
	waits := regexp.MustCompile(`(?i)\bwaits?\b|not in OPERA Cloud yet|not in the cloud yet|on a later run`)
	warning := regexp.MustCompile(`SeverityWarning|"warning"`)
	for _, dir := range []string{".", "../utility", "../preflight"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for n, line := range strings.Split(string(b), "\n") {
				code, _, _ := strings.Cut(line, "//") // comments may say "wait"
				if warning.MatchString(code) && waits.MatchString(code) {
					t.Errorf("%s:%d raises a waiting message as a warning: %s", f, n+1, strings.TrimSpace(line))
				}
			}
		}
	}
}
