package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestUpdatePostNeedsHotelCodePerAction (phase 22c): an action posts only after its own check
// found something to send and with the hotel code typed; a post closes it again.
func TestUpdatePostNeedsHotelCodePerAction(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	if acts := a.UpdateActions(); len(acts) == 0 || acts[0].Name != "remove-stamp" || acts[0].File {
		t.Fatalf("actions = %+v", acts)
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG", 0); err == nil {
		t.Fatal("posted without a check")
	}
	if _, err := a.UpdateCheck("nope", ""); err == nil {
		t.Error("an unknown action was checked")
	}
	f.checkOut = `[{"key":"29464","line":1,"profile":"7970519","status":"Ready"}]`
	if _, err := a.UpdateCheck("remove-stamp", ""); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Equal(last[len(last)-3:], []string{"update", "check", "remove-stamp"}) {
		t.Errorf("check args = %v", last)
	}
	n := len(f.calls)
	for _, code := range []string{"", "HRSSG-UAT", "X"} {
		if _, err := a.UpdatePost("remove-stamp", "", code, 0); err == nil {
			t.Errorf("posted with code %q", code)
		}
	}
	if len(f.calls) != n {
		t.Fatal("a refused post reached the CLI")
	}
	if _, err := a.UpdatePost("remove-stamp", "", " hrssg ", 0); err != nil || !slices.Contains(f.calls[len(f.calls)-1], "update") || !slices.Contains(f.calls[len(f.calls)-1], "post") {
		t.Fatalf("post with the code: %v %v", err, f.calls[len(f.calls)-1])
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG", 0); err == nil {
		t.Error("a second post without a new check")
	}
	f.checkOut = `[{"key":"29464","line":1,"profile":"7970519","status":"Done"}]`
	a.UpdateCheck("remove-stamp", "")
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG", 0); err == nil {
		t.Error("posted after a check with nothing to send")
	}
}

// TestUpdateActionsGroupTemplate (phase 24b): a field action carries its group and template;
// remove-stamp has neither, so it stays a tab of Update OPERA Cloud.
func TestUpdateActionsGroupTemplate(t *testing.T) {
	a, _ := hotelsApp(t, legacySetup(t))
	byName := map[string]UpdateAction{}
	for _, u := range a.UpdateActions() {
		byName[u.Name] = u
	}
	n, s := byName["profile-note"], byName["remove-stamp"]
	if n.Group != "Profile" || len(n.Template) != 4 || n.Template[0].Name != "NAME_ID" || n.Template[1].Mapping != "CommentTypeProfileMapping.json" {
		t.Errorf("profile-note = %+v", n)
	}
	if s.Group != "" || s.Template != nil {
		t.Errorf("remove-stamp = %+v", s)
	}
}

// TestUpdateTemplateWritesCSV: the template is the header and one example line; .csv is added;
// an action without a template is refused.
func TestUpdateTemplateWritesCSV(t *testing.T) {
	a, _ := hotelsApp(t, legacySetup(t))
	path, err := a.UpdateTemplate("profile-note", filepath.Join(t.TempDir(), "notes"))
	if err != nil || !strings.HasSuffix(path, "notes.csv") {
		t.Fatalf("%s %v", path, err)
	}
	b, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || strings.TrimSpace(lines[0]) != "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES" || !strings.HasPrefix(lines[1], "29464,GEN,") {
		t.Errorf("template = %q", b)
	}
	if _, err := a.UpdateTemplate("remove-stamp", path); err == nil {
		t.Error("remove-stamp has a template")
	}
}

// TestUpdatePostLimit: the number of lines reaches the CLI as --limit; 0 sends all; a negative
// number is refused before the CLI; the gate (check + hotel code) still holds.
func TestUpdatePostLimit(t *testing.T) {
	a, f := hotelsApp(t, legacySetup(t))
	csv := filepath.Join(t.TempDir(), "notes.csv")
	os.WriteFile(csv, []byte("NAME_ID,NOTE_CODE,NOTES\n29464,GEN,x\n"), 0o644)
	if _, err := a.UpdatePost("profile-note", csv, "HRSSG", 1); err == nil {
		t.Fatal("posted without a check")
	}
	f.checkOut = `[{"key":"29464","line":2,"profile":"7970519","status":"Ready"}]`
	if _, err := a.UpdateCheck("profile-note", csv); err != nil {
		t.Fatal(err)
	}
	n := len(f.calls)
	if _, err := a.UpdatePost("profile-note", csv, "HRSSG", -1); err == nil || len(f.calls) != n {
		t.Fatal("a negative number was posted")
	}
	if _, err := a.UpdatePost("profile-note", csv, "HRSSG", 1); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	i := slices.Index(last, "--limit")
	if i < 0 || last[i+1] != "1" || !slices.Contains(last, "post") || last[len(last)-2] != "profile-note" {
		t.Errorf("post args = %v", last)
	}
	a.UpdateCheck("profile-note", csv)
	a.UpdatePost("profile-note", csv, "HRSSG", 0)
	if slices.Contains(f.calls[len(f.calls)-1], "--limit") {
		t.Errorf("limit 0 sent --limit: %v", f.calls[len(f.calls)-1])
	}
}

// TestUpdateSaveNotSent: the lines not sent are written with the template's columns (read
// through the aliases, in template order) and the reason; a line not in the file is refused.
func TestUpdateSaveNotSent(t *testing.T) {
	a, _ := hotelsApp(t, legacySetup(t))
	dir := t.TempDir()
	csv := filepath.Join(dir, "notes.csv")
	os.WriteFile(csv, []byte("NOTES,Name_ID,NOTE_CODE,EXTRA\nfirst,29464,GEN,a\n\"second, with comma\",30001,XYZ,b\n"), 0o644)
	path, err := a.UpdateSaveNotSent("profile-note", csv, filepath.Join(dir, "out"), []NotSentLine{{Line: 3, Reason: "NOTE_CODE: no mapping"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES,REASON\n30001,XYZ,,\"second, with comma\",NOTE_CODE: no mapping\n"
	if string(b) != want {
		t.Errorf("file\n got %q\nwant %q", b, want)
	}
	if _, err := a.UpdateSaveNotSent("profile-note", csv, filepath.Join(dir, "out2"), []NotSentLine{{Line: 9}}); err == nil {
		t.Error("a line not in the file was saved")
	}
}
