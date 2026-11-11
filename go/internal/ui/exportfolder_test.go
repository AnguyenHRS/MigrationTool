package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestExportFolderInsideHotel (phase 20v): with hotel workspaces on, the export folder is a
// subfolder of the selected hotel's folder, never the hotel folder itself nor its mapping,
// catalogue or runs folders; SetExportFolder, Validate, DryRun, PostGate and PostRecords refuse
// any other folder. Working-folder mode accepts any folder.
func TestExportFolderInsideHotel(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SelectHotel("HRSSG-UAT"); err != nil {
		t.Fatal(err)
	}
	hotel := filepath.Join(root, hotelsDir, "HRSSG-UAT")
	outside := t.TempDir()
	for _, c := range []struct {
		folder string
		ok     bool
	}{
		{filepath.Join(hotelsDir, "HRSSG-UAT", "samples"), true},
		{filepath.Join(hotel, "samples"), true},
		{filepath.Join(hotel, "a", "b"), true},
		{filepath.Join(strings.ToUpper(hotelsDir), "hrssg-uat", "Samples"), true},
		{filepath.Join(hotel, "runs-old"), true}, // only the folders themselves are reserved
		{hotel, false},
		{filepath.Join(hotelsDir, "HRSSG-UAT"), false},
		{filepath.Join(hotel, "runs"), false},
		{filepath.Join(hotel, "RUNS", "x"), false},
		{filepath.Join(hotel, "Mapping"), false},
		{filepath.Join(hotel, "catalogue"), false},
		{filepath.Join(hotel, "samples", "..", "runs"), false},
		{filepath.Join(hotel, ".."), false},
		{filepath.Join(hotelsDir, "OTHER-UAT", "samples"), false},
		{filepath.Join("runs", "Migration"), false},
		{"in", false},
		{filepath.Join("..", "outside"), false},
		{outside, false},
	} {
		err := a.checkExportFolder(c.folder)
		if (err == nil) != c.ok {
			t.Errorf("%s: accepted %v, want %v (%v)", c.folder, err == nil, c.ok, err)
		}
		if err != nil && !strings.Contains(err.Error(), filepath.Join(hotelsDir, "HRSSG-UAT")) {
			t.Errorf("%s: %v does not name the hotel folder", c.folder, err)
		}
	}

	// A link inside the hotel folder that points outside is judged by where it points.
	link := filepath.Join(hotel, "linked")
	if makeDirLink(link, outside) {
		if err := a.checkExportFolder(link); err == nil {
			t.Error("a link to a folder outside the hotel was accepted")
		}
		if err := a.checkExportFolder(filepath.Join(link, "sub")); err == nil {
			t.Error("a folder below a link to outside was accepted")
		}
	} else {
		t.Log("no folder link made here: the link case is skipped")
	}

	// SetExportFolder refuses without saving; an accepted folder is saved; empty clears.
	saved := a.ExportFolder()
	if err := a.SetExportFolder(filepath.Join(hotel, "runs")); err == nil || a.ExportFolder() != saved {
		t.Errorf("runs saved: err %v, folder %q", err, a.ExportFolder())
	}
	ok := filepath.Join(hotelsDir, "HRSSG-UAT", "samples")
	if err := a.SetExportFolder(ok); err != nil || a.ExportFolder() != ok {
		t.Errorf("samples refused: err %v, folder %q", err, a.ExportFolder())
	}
	if err := a.SetExportFolder(""); err != nil {
		t.Errorf("clearing refused: %v", err)
	}

	// The commands refuse a folder outside before any CLI call.
	os.MkdirAll(filepath.Join(root, "in"), 0o755)
	before := len(f.calls)
	if _, err := a.Validate("in", false, false, false); err == nil {
		t.Error("Validate ran on a folder outside the hotel")
	}
	if _, err := a.Validate("in", true, false, false); err == nil {
		t.Error("the offline Validate ran on a folder outside the hotel")
	}
	if _, err := a.DryRun("in", PostChoice{}); err == nil {
		t.Error("DryRun ran on a folder outside the hotel")
	}
	g := a.PostGate("in")
	if g.Validated || g.DryRun || !strings.Contains(g.Reason, "choose a folder inside") {
		t.Errorf("gate of a folder outside %+v", g)
	}
	if _, err := a.PostRecords("in", PostChoice{}, 1, "HRSSG"); err == nil || !strings.Contains(err.Error(), "choose a folder inside") {
		t.Errorf("PostRecords of a folder outside: %v", err)
	}
	if len(f.calls) != before {
		t.Errorf("%d CLI calls for a folder outside the hotel", len(f.calls)-before)
	}

	// Browse opens in the hotel folder unless the start is a folder the check accepts.
	var start string
	a.PickFolder = func(_, s string) (string, error) { start = s; return "", nil }
	for in, want := range map[string]string{
		"":                              hotel,
		"in":                            hotel,
		filepath.Join(hotel, "runs"):    hotel,
		filepath.Join(hotel, "samples"): filepath.Join(hotel, "samples"),
	} {
		if _, err := a.BrowseExportFolder(in); err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(filepath.Clean(start), filepath.Clean(want)) {
			t.Errorf("Browse from %q opened in %s, want %s", in, start, want)
		}
	}

	// Working-folder mode (no hotel workspaces): any folder, as before 20v.
	w, _, _ := testApp(t)
	for _, folder := range []string{"in", outside, filepath.Join("runs", "Migration")} {
		if err := w.SetExportFolder(folder); err != nil {
			t.Errorf("working-folder mode refused %s: %v", folder, err)
		}
	}
	w.PickFolder = func(_, s string) (string, error) { start = s; return "", nil }
	w.BrowseExportFolder("in")
	if start != w.abs("in") {
		t.Errorf("working-folder Browse opened in %s", start)
	}
}

// makeDirLink makes link point to target: a symlink, or on Windows a junction when symlinks
// need rights the test does not have. False when neither works.
func makeDirLink(link, target string) bool {
	if os.Symlink(target, link) == nil {
		return true
	}
	if runtime.GOOS == "windows" {
		return exec.Command("cmd", "/c", "mklink", "/J", link, target).Run() == nil
	}
	return false
}
