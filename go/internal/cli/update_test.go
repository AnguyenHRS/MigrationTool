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

// TestUpdateTemplateCLI: `update template profile-note` prints the header and one example
// line; a job-store action has no template.
func TestUpdateTemplateCLI(t *testing.T) {
	code, out, errs := runUpdateArgs(t, t.TempDir(), "template", "profile-note")
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n")), "\n")
	if code != exitOK || len(lines) != 2 || lines[0] != "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES" || !strings.HasPrefix(lines[1], "29464,GEN,") {
		t.Errorf("exit %d, %q %s", code, out, errs)
	}
	if code, _, errs := runUpdateArgs(t, t.TempDir(), "template", "remove-stamp"); code != exitError || !strings.Contains(errs, "no CSV template") {
		t.Errorf("remove-stamp: exit %d, %s", code, errs)
	}
}

// TestUpdateListGroupTemplate: a field action lists its group and template; remove-stamp has
// neither.
func TestUpdateListGroupTemplate(t *testing.T) {
	_, out, _ := runUpdateArgs(t, t.TempDir(), "list")
	var got []updateAction
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	byName := map[string]updateAction{}
	for _, a := range got {
		byName[a.Name] = a
	}
	n, s := byName["profile-note"], byName["remove-stamp"]
	if !n.File || n.Group != "Profile" || len(n.Template) != 4 || n.Template[0].Name != "NAME_ID" || !n.Template[0].Required {
		t.Errorf("profile-note = %+v", n)
	}
	if s.Group != "" || s.Template != nil || !strings.Contains(out, `"aliases"`) {
		t.Errorf("remove-stamp = %+v", s)
	}
}

// TestUpdateLimitOnPostOnly: --limit belongs to post, and is never negative.
func TestUpdateLimitOnPostOnly(t *testing.T) {
	dir := t.TempDir()
	csv := filepath.Join(dir, "n.csv")
	os.WriteFile(csv, []byte("NAME_ID,NOTE_CODE,NOTES\n1,GEN,x\n"), 0o644)
	for _, args := range [][]string{{"check", "--limit", "1", "profile-note", csv}, {"post", "--limit", "-1", "profile-note", csv}} {
		if code, _, errs := runUpdateArgs(t, dir, args...); code != exitError || !strings.Contains(errs, "usage") {
			t.Errorf("%v: exit %d, %s", args, code, errs)
		}
	}
}
