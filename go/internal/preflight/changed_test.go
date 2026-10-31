package preflight

import "testing"

// TestFileOutcomesUpdate: a file set aside (UpdateYN = No) is Update, the others as before.
func TestFileOutcomesUpdate(t *testing.T) {
	files := []string{"in/a.xml", "in/b.xml", "in/c.xml"}
	issues := []Issue{{File: "in/b.xml", Severity: "error", Problem: "x"}}
	out := FileOutcomes(files, issues, Facts{Changed: map[string]bool{"in/a.xml": true}})
	if out["in/a.xml"] != FileUpdate || out["in/b.xml"] != FileFailed || out["in/c.xml"] != FileReady {
		t.Errorf("%v", out)
	}
}
