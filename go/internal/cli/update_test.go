package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runUpdateArgs(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	settings := filepath.Join(dir, "settings.json")
	if _, err := os.Stat(settings); err != nil {
		os.WriteFile(settings, []byte(`{}`), 0o644)
	}
	var out, errb bytes.Buffer
	all := append([]string{"--settings", settings, "--store", filepath.Join(dir, "store.db"), "--env", filepath.Join(dir, "none.env"), "update"}, args...)
	code := run(context.Background(), all, &out, &errb)
	return code, out.String(), errb.String()
}

// TestUpdateListCLI: `update list` names the actions in tab order, with their input.
func TestUpdateListCLI(t *testing.T) {
	code, out, errs := runUpdateArgs(t, t.TempDir(), "list")
	var got []updateAction
	if code != exitOK || json.Unmarshal([]byte(out), &got) != nil || len(got) == 0 || got[0].Name != "remove-stamp" || got[0].File {
		t.Errorf("exit %d, %s %s", code, out, errs)
	}
}

// TestUpdateUnknownAction: an unknown action stops (exit 2) and names the actions.
func TestUpdateUnknownAction(t *testing.T) {
	code, _, errs := runUpdateArgs(t, t.TempDir(), "check", "notes")
	if code != exitError || !strings.Contains(errs, `unknown action "notes"`) || !strings.Contains(errs, "remove-stamp") {
		t.Errorf("exit %d, %s", code, errs)
	}
	if code, _, errs := runUpdateArgs(t, t.TempDir(), "check", "--dry-run", "remove-stamp"); code != exitError || !strings.Contains(errs, "usage") {
		t.Errorf("check --dry-run: exit %d, %s", code, errs)
	}
}

// TestUpdateActionWithoutFile: remove-stamp reads the job store; a file given to it is refused.
func TestUpdateActionWithoutFile(t *testing.T) {
	dir := t.TempDir()
	csv := filepath.Join(dir, "x.csv")
	os.WriteFile(csv, []byte("A\n1\n"), 0o644)
	code, _, errs := runUpdateArgs(t, dir, "post", "--dry-run", "remove-stamp", csv)
	if code != exitError || !strings.Contains(errs, "reads the job store, not a file") {
		t.Errorf("exit %d, %s", code, errs)
	}
}

// TestUpdateRemoveStampNeedsSetting: without v5IdKeywordType there is no stamp, so the command
// stops (exit 2) before it creates a store or calls OPERA Cloud.
func TestUpdateRemoveStampNeedsSetting(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range [][]string{{"check", "remove-stamp"}, {"post", "--dry-run", "remove-stamp"}, {"post", "remove-stamp"}} {
		if code, _, errs := runUpdateArgs(t, dir, sub...); code != exitError || !strings.Contains(errs, "v5IdKeywordType is not set") {
			t.Errorf("%v: exit %d, %s", sub, code, errs)
		}
	}
	os.Remove(filepath.Join(dir, "store.db.lock"))
	if _, err := os.Stat(filepath.Join(dir, "store.db")); err == nil {
		t.Error("a store was created")
	}
}
