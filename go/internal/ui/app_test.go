package ui

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/agent"
	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/excelmap"
	"oxi2ohip/internal/mapping"

	"github.com/xuri/excelize/v2"
)

// fakeCLI answers each command with canned output and records the arguments.
type fakeCLI struct {
	calls    [][]string
	settings map[string]any // the settings file the last command got
	issues   string         // validate output
	files    string         // validate --files output; "" = derived from issues (fileOutcomes)
	errors   int            // dry-run errors
	codes    string         // mapping codes output
	checkErr bool           // utility check finds an error (exit 1)
	checkOut string         // utility check output instead (exit 1 when it has an Error line)
	postOut  string         // utility post output instead (phase 20e: the rows a post leaves)
	tracking string         // monitor reservations output (phase 20h)
	avail    string         // monitor availability output (phase 20h)
}

func (f *fakeCLI) run(_ context.Context, args []string, stdout, stderr io.Writer) int {
	f.calls = append(f.calls, args)
	cmd := ""
	for i, a := range args {
		if !strings.HasPrefix(a, "--") && (i == 0 || !strings.HasPrefix(args[i-1], "--") || args[i-1] == "--verbose") {
			cmd = a
			break
		}
	}
	for i, a := range args {
		if a == "--settings" {
			raw, _ := os.ReadFile(args[i+1])
			f.settings = map[string]any{}
			json.Unmarshal(raw, &f.settings)
		}
	}
	switch cmd {
	case "catalogue":
		for i, a := range args {
			if a == "--out" {
				writeEmptySnapshot(args[i+1]) // what `catalogue snapshot` leaves: every list, no items
			}
		}
	case "validate":
		fmt.Fprint(stdout, f.issues)
		for i, a := range args {
			if a == "--files" {
				os.WriteFile(args[i+1], []byte(f.fileOutcomes(args)), 0o644)
			}
		}
	case "post":
		for _, a := range args {
			if a == "--dry-run" {
				fmt.Fprintf(stdout, `{"problems":{"errors":%d,"warnings":0}}`, f.errors)
				return 0
			}
		}
		fmt.Fprintln(stderr, "reservation 1: created 900")
		fmt.Fprint(stdout, `{"mode":"post"}`)
	case "monitor":
		if slices.Contains(args, "reservations") {
			fmt.Fprint(stdout, cmp.Or(f.tracking, "{}"))
		} else {
			fmt.Fprint(stdout, cmp.Or(f.avail, "{}"))
		}
	case "mapping":
		fmt.Fprint(stdout, f.codes)
	case "ping":
		fmt.Fprint(stdout, "business date 2025-11-20\n")
	case "utility", "update":
		if slices.Contains(args, "post") && f.postOut != "" {
			fmt.Fprint(stdout, f.postOut)
			return 0
		}
		if slices.Contains(args, "check") && f.checkOut != "" {
			fmt.Fprint(stdout, f.checkOut)
			if strings.Contains(f.checkOut, `"Error"`) {
				return 1
			}
			return 0
		}
		if slices.Contains(args, "check") && f.checkErr {
			fmt.Fprint(stdout, `[{"key":"0101","line":2,"status":"Error"}]`)
			return 1
		}
		fmt.Fprint(stdout, `[]`)
	}
	return 0
}

// fileOutcomes is f.files, or else what an issue list without files gives: nothing sorted
// when it has an error, every XML file of the folder Ready otherwise.
func (f *fakeCLI) fileOutcomes(args []string) string {
	if f.files != "" || strings.Contains(f.issues, `"error"`) {
		return cmp.Or(f.files, "{}")
	}
	out := map[string]string{}
	for i, a := range args {
		if a == "validate" {
			files, _ := listXML(args[i+1], false)
			for _, x := range files {
				out[filepath.ToSlash(x)] = "Ready"
			}
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func testApp(t *testing.T) (*App, *fakeCLI, string) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "in"), 0o755)
	os.WriteFile(filepath.Join(root, "in", "a.xml"), []byte("<x/>"), 0o644)
	os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"workers":2,"cancellationSync":true}`), 0o644)
	os.MkdirAll(filepath.Join(root, "runs"), 0o755)
	f := &fakeCLI{issues: `[]`}
	a := New(root)
	a.run = f.run
	return a, f, root
}

// TestPostGate: a live post is refused until a clean online validate and a clean dry run of the
// same files; a changed file closes the gate again; the choice reaches the run's settings
// (the options come from settings.json, whatever the screen sends).
func TestPostGate(t *testing.T) {
	a, f, root := testApp(t)
	var logged []string
	a.Emit = func(ev string, d any) { logged = append(logged, ev+":"+fmt.Sprint(d)) }

	if _, err := a.livePost(context.Background(), "in", PostChoice{}, nil); err == nil || !strings.Contains(err.Error(), "online check") {
		t.Fatalf("post without validate: %v", err)
	}
	a.Validate("in", true, false, false) // offline does not count
	if g := a.PostGate("in"); g.Validated {
		t.Error("offline validate opened the gate")
	}
	f.issues = `[{"severity":"error","problem":"x"}]`
	a.Validate("in", false, false, false)
	if g := a.PostGate("in"); g.Validated {
		t.Error("validate with errors opened the gate")
	}
	f.issues = `[{"severity":"warning","problem":"x"}]`
	a.Validate("in", false, false, false)
	f.errors = 1
	a.DryRun("in", PostChoice{})
	if g := a.PostGate("in"); !g.Validated || g.DryRun || !strings.Contains(g.Reason, "dry run") {
		t.Errorf("gate after dry run with errors %+v", g)
	}
	f.errors = 0
	a.DryRun("in", PostChoice{})
	if g := a.PostGate("in"); g.Reason != "" {
		t.Fatalf("gate %+v", g)
	}
	r, err := a.livePost(context.Background(), "in", PostChoice{CheckIn: true}, nil)
	if err != nil || r.ExitCode != 0 || string(r.Output) != `{"mode":"post"}` {
		t.Fatalf("post %+v %v", r, err)
	}
	if f.settings["checkIn"] != true || f.settings["combineShares"] != true || f.settings["cancellationSync"] != true || f.settings["workers"] != float64(2) {
		t.Errorf("run settings %v", f.settings)
	}
	if len(logged) == 0 || logged[len(logged)-1] != "log:reservation 1: created 900" {
		t.Errorf("log events %v", logged)
	}
	left, _ := filepath.Glob(filepath.Join(root, "runs", "settings-ui-*.json"))
	if len(left) != 0 {
		t.Errorf("run settings left behind: %v", left)
	}

	os.WriteFile(filepath.Join(root, "in", "a.xml"), []byte("<y/>"), 0o644)
	if g := a.PostGate("in"); g.Reason == "" {
		t.Error("changed export kept the gate open")
	}
}

// TestPostGateFilesLeave (user decision 2026-11-10): a file that leaves the folder after the
// check and the dry run (posted and sorted, or moved out) keeps the gate open, so the rest is
// posted without a new check; a file added or changed, or changed settings, close it; a
// fingerprint saved before this rule reads as closed.
func TestPostGateFilesLeave(t *testing.T) {
	a, _, root := testApp(t)
	in := func(name string) string { return filepath.Join(root, "in", name) }
	os.WriteFile(in("b.xml"), []byte("<b/>"), 0o644)
	a.Validate("in", false, false, false)
	a.DryRun("in", PostChoice{})
	if g := a.PostGate("in"); g.Reason != "" {
		t.Fatalf("gate %+v", g)
	}
	os.Rename(in("a.xml"), filepath.Join(root, "a.xml")) // posted: sorted out of the folder
	if g := a.PostGate("in"); g.Reason != "" || g.Files != 1 {
		t.Errorf("a file that left closed the gate: %+v", g)
	}
	if _, err := a.livePost(context.Background(), "in", PostChoice{}, nil); err != nil {
		t.Errorf("post of the rest: %v", err)
	}
	os.WriteFile(in("c.xml"), []byte("<c/>"), 0o644)
	if g := a.PostGate("in"); g.Validated || g.DryRun {
		t.Errorf("an added file kept the gate open: %+v", g)
	}
	os.Remove(in("c.xml"))
	os.WriteFile(in("b.xml"), []byte("<b2/>"), 0o644)
	if g := a.PostGate("in"); g.Validated {
		t.Errorf("a changed file kept the gate open: %+v", g)
	}
	os.WriteFile(in("b.xml"), []byte("<b/>"), 0o644)
	if g := a.PostGate("in"); g.Reason != "" {
		t.Errorf("the checked files again: %+v", g)
	}
	os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"workers":3}`), 0o644)
	if g := a.PostGate("in"); g.Validated {
		t.Errorf("changed settings kept the gate open: %+v", g)
	}
	a.Validate("in", false, false, false)
	a.mu.Lock()
	a.validated[a.abs("in")] = "0123abcd" // the one hash of before this rule
	a.mu.Unlock()
	if g := a.PostGate("in"); g.Validated {
		t.Errorf("an old fingerprint opened the gate: %+v", g)
	}
}

// TestPostGateEmptyFolder (phase 20u): a folder with no XML file is never open; seeing it empty
// ends the round (the check, dry run, forced and cancel choice are forgotten, also in the saved
// state; the last post stays), so a new export needs Check and Review again.
func TestPostGateEmptyFolder(t *testing.T) {
	root := legacySetup(t) // hotel workspaces: the gate is saved with the hotel
	a, _ := hotelsApp(t, root)
	replaceStore(t, filepath.Join(root, hotelsDir, "HRSSG-UAT", "store", "store.db")) // the fixture's placeholder is no store
	empty := filepath.Join(hotelsDir, "HRSSG-UAT", "empty")
	os.MkdirAll(a.abs(empty), 0o755)
	if g := a.PostGate(empty); g.Reason != noFilesReason || g.Files != 0 || g.Validated || g.DryRun {
		t.Errorf("empty folder %+v", g)
	}
	dir := hotelIn(t, root, "HRSSG-UAT")
	a.Validate(dir, false, false, true)
	a.DryRun(dir, PostChoice{CancellationSync: true})
	if g := a.PostGate(dir); g.Reason != "" || g.Files != 1 {
		t.Fatalf("gate %+v", g)
	}
	in := a.abs(dir)
	a.mu.Lock()
	a.dryOut[in] = filepath.Join(root, "runs", "dry")
	a.lastPost[in] = filepath.Join(root, "runs", "post")
	a.mu.Unlock()
	os.Rename(filepath.Join(in, "a.xml"), filepath.Join(root, "a.xml")) // the last file posted and sorted
	if g := a.PostGate(dir); g.Reason != noFilesReason || g.Files != 0 || g.Validated || g.DryRun || g.Forced {
		t.Errorf("after the last file left %+v", g)
	}
	a.mu.Lock()
	_, v := a.validated[in]
	_, d := a.dryRun[in]
	_, o := a.dryOut[in]
	_, f := a.forced[in]
	_, c := a.dryCancel[in]
	post := a.lastPost[in]
	a.mu.Unlock()
	if v || d || o || f || c || post == "" {
		t.Errorf("round not ended: validated %v dryRun %v dryOut %v forced %v dryCancel %v lastPost %q", v, d, o, f, c, post)
	}
	// The saved state agrees: a restart reads the same.
	b, _ := hotelsApp(t, root)
	b.mu.Lock()
	_, v = b.validated[in]
	_, d = b.dryRun[in]
	post = b.lastPost[in]
	b.mu.Unlock()
	if v || d || post == "" {
		t.Errorf("saved state: validated %v dryRun %v lastPost %q", v, d, post)
	}
	// The next export: closed until Check and Review run on it.
	os.WriteFile(filepath.Join(in, "next.xml"), []byte("<n/>"), 0o644)
	if g := a.PostGate(dir); g.Validated || g.DryRun || g.Files != 1 {
		t.Errorf("a new file opened the gate %+v", g)
	}
	a.Validate(dir, false, false, false)
	if g := a.PostGate(dir); !g.Validated || g.DryRun {
		t.Errorf("after Check %+v", g)
	}
	a.DryRun(dir, PostChoice{})
	if g := a.PostGate(dir); g.Reason != "" {
		t.Errorf("after Check and Review %+v", g)
	}
}

// TestPostCancelChoice (decisions.md 2026-10-24): validate checks cancelled reservations as
// posted; the dry run gets the choice, and a post whose cancel choice is not the dry run's is
// refused.
func TestPostCancelChoice(t *testing.T) {
	a, f, root := testApp(t)
	f.issues = `[]`
	a.Validate("in", false, false, false)
	if f.settings["cancellationSync"] != true {
		t.Errorf("validate settings %v", f.settings)
	}
	// The screen's choice does not count: settings.json has Cancel reservations on.
	a.DryRun("in", PostChoice{})
	if f.settings["cancellationSync"] != true {
		t.Errorf("dry run settings %v", f.settings)
	}
	if r, err := a.livePost(context.Background(), "in", PostChoice{}, nil); err != nil || r.ExitCode != 0 || f.settings["cancellationSync"] != true {
		t.Errorf("post %+v %v, settings %v", r, err, f.settings)
	}
	// settings.json changed after the dry run: the gate closes (the settings are in its fingerprint).
	os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"workers":2,"cancellationSync":false}`), 0o644)
	if _, err := a.livePost(context.Background(), "in", PostChoice{}, nil); err == nil {
		t.Errorf("post after settings.json changed")
	}
}

// TestMappingEditor: files of a copy are listed, edited and saved in their layout; the shared
// mapping/ folder is read-only.
func TestMappingEditor(t *testing.T) {
	a, _, root := testApp(t)
	src, _ := os.ReadFile("../../../mapping/EmailTypesMapping.json")
	for _, dir := range []string{"mapping", "runs/mapping-copy"} {
		os.MkdirAll(filepath.Join(root, dir), 0o755)
		os.WriteFile(filepath.Join(root, dir, "EmailTypesMapping.json"), src, 0o644)
	}

	p := a.Paths()
	p.Mapping = "mapping"
	a.setPaths(p)
	d, err := a.ReadMapping("EmailTypesMapping.json")
	if err != nil || !d.ReadOnly {
		t.Fatalf("shared folder %+v %v", d, err)
	}
	if _, err := a.SaveMapping("EmailTypesMapping.json", *d.Doc); err == nil {
		t.Error("saved into the shared mapping folder")
	}

	p.Mapping = "runs/mapping-copy"
	a.setPaths(p)
	files, _ := a.MappingFiles()
	if len(files) != 8 || files[2].CloudCodes != 1 || files[2].V5Codes != 4 || files[2].Conflicts != 0 || files[2].Optional ||
		files[0].Name != mapping.BlockNoteTypeFile+".json" || !files[0].Missing || files[0].Optional ||
		files[3].Name != mapping.PreferenceGlobalFile+".json" || !files[3].Missing || !files[3].Optional ||
		files[4].Name != mapping.PreferencePairFile+".json" || !files[4].Missing || !files[4].Optional ||
		files[1].Name != mapping.CancellationReasonFile+".json" || !files[1].Missing || files[1].Optional ||
		files[5].Name != mapping.KeywordTypeFile+".json" || !files[5].Missing || files[5].Optional ||
		files[6].Name != mapping.OutOfOrderReasonFile+".json" || !files[6].Missing || files[6].Optional ||
		files[7].Name != mapping.RelationshipFile+".json" || !files[7].Missing || files[7].Optional {
		t.Errorf("files %+v", files) // the optional files are listed though the folder lacks them; only the pair and Global files list exceptions
	}
	d, _ = a.ReadMapping("EmailTypesMapping.json")
	edited := mapping.Doc{DefaultValue: d.Doc.DefaultValue, Collection: append(d.Doc.Collection, mapping.Entry{Cloud: "WORK", V5: []string{" BUS ", ""}})}
	if _, err := a.SaveMapping("EmailTypesMapping.json", edited); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "runs/mapping-copy/EmailTypesMapping.json"))
	if !strings.Contains(string(got), "\"WORK\": [\r\n      \"BUS\"\r\n    ]") || !strings.Contains(string(got), `"migrateAsIs": false`) {
		t.Errorf("saved %q", got)
	}
	if _, err := a.ReadMapping("../x.json"); err == nil {
		t.Error("path outside the folder accepted")
	}
}

// TestPreferencePairFile: the optional pair file reads as empty while the folder lacks it, and
// the first save creates it in the original format.
func TestPreferencePairFile(t *testing.T) {
	a, _, root := testApp(t)
	os.MkdirAll(filepath.Join(root, "runs/mapping-copy"), 0o755)
	p := a.Paths()
	p.Mapping = "runs/mapping-copy"
	a.setPaths(p)
	name := mapping.PreferencePairFile + ".json"
	d, err := a.ReadMapping(name)
	if err != nil || len(d.Doc.Collection) != 0 {
		t.Fatalf("missing pair file: %+v %v", d, err)
	}
	if _, err := a.ReadMapping("EmailTypesMapping.json"); err == nil {
		t.Error("a missing required file read as empty")
	}
	if _, err := a.SaveMapping(name, mapping.Doc{Collection: []mapping.Entry{{Cloud: "SMOKING|NS", V5: []string{"SPE|NS"}}}}); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(filepath.Join(root, "runs/mapping-copy"))
	if err != nil || len(set.Problems) > 0 || strings.Join(set.File(mapping.PreferencePairFile).Collection["SMOKING|NS"], ",") != "SPE|NS" {
		t.Fatalf("saved pair file: %v %v", err, set)
	}
	if files, _ := a.MappingFiles(); len(files) != 7 || files[3].Missing || !files[3].Optional || files[3].V5Codes != 1 {
		t.Errorf("files %+v", files)
	}
}

// TestPreferencePairSync: saving pairs keeps HotelPreferencesToGroupMapping in step (decisions.md
// 2026-10-23): a moved code is listed under its group, a changed group moves it, a removed pair
// takes it out, a code whose pairs go to two groups is left out; other entries stay.
func TestPreferencePairSync(t *testing.T) {
	a, _, root := testApp(t)
	dir := filepath.Join(root, "runs/mapping-copy")
	os.MkdirAll(dir, 0o755)
	togroup, _ := os.ReadFile("../../../mapping/HotelPreferencesToGroupMapping.json")
	os.WriteFile(filepath.Join(dir, "HotelPreferencesToGroupMapping.json"), togroup, 0o644)
	p := a.Paths()
	p.Mapping = "runs/mapping-copy"
	a.setPaths(p)
	pairs := mapping.PreferencePairFile + ".json"
	toGroup := func() map[string][]string {
		t.Helper()
		set, err := mapping.Load(dir)
		if err != nil || len(set.Problems) > 0 {
			t.Fatalf("load: %v %v", err, set.Problems)
		}
		return set.File(mapping.PreferenceToGroupFile).Collection
	}
	save := func(entries ...mapping.Entry) string {
		t.Helper()
		d, err := a.SaveMapping(pairs, mapping.Doc{Collection: entries})
		if err != nil {
			t.Fatal(err)
		}
		return d.Note
	}

	note := save(mapping.Entry{Cloud: "SMOKING|NS", V5: []string{"SPE|NS"}}, mapping.Entry{Cloud: "ROOM FEATURES|ADJ", V5: []string{"SPE|ADJ"}})
	g := toGroup()
	if strings.Join(g["SMOKING"], ",") != "PRS,NS" || strings.Join(g["ROOM FEATURES"], ",") != "FEA,ADJ" || strings.Join(g["SPECIALS"], ",") != "SPE" || !strings.Contains(note, "NS → SMOKING") {
		t.Errorf("added: %v; %q", g, note)
	}
	note = save(mapping.Entry{Cloud: "SPECIALS|NS", V5: []string{"SPE|NS"}})
	g = toGroup()
	if strings.Join(g["SPECIALS"], ",") != "SPE,NS" || strings.Join(g["SMOKING"], ",") != "PRS" || strings.Join(g["ROOM FEATURES"], ",") != "FEA" || !strings.Contains(note, "removed ADJ") {
		t.Errorf("changed and removed: %v; %q", g, note)
	}
	note = save(mapping.Entry{Cloud: "SPECIALS|NS", V5: []string{"SPE|NS"}}, mapping.Entry{Cloud: "SMOKING|NS", V5: []string{"PRS|NS"}})
	g = toGroup()
	if strings.Join(g["SPECIALS"], ",") != "SPE" || !strings.Contains(note, "left out") {
		t.Errorf("two groups: %v; %q", g, note)
	}
	if note := save(mapping.Entry{Cloud: "SPECIALS|NS", V5: []string{"SPE|NS"}}, mapping.Entry{Cloud: "SMOKING|NS", V5: []string{"PRS|NS"}}); note != "" {
		t.Errorf("unchanged pairs: %q", note)
	}
}

// TestEnvNoValues: the Connection screen gets which keys are set, never their values.
func TestEnvNoValues(t *testing.T) {
	a, f, root := testApp(t)
	if _, err := a.SaveEnv(map[string]string{"OHIP_CLIENT_SECRET": "top-secret", "OHIP_URL": "https://x.oc-test.com"}); err != nil {
		t.Fatal(err)
	}
	s, _ := a.EnvStatus()
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "top-secret") || !s.Set["OHIP_CLIENT_SECRET"] || !s.UAT || s.Path != filepath.Join(root, ".env") {
		t.Errorf("status %s", raw)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".env")); !strings.Contains(string(b), "OHIP_CLIENT_SECRET=top-secret") {
		t.Errorf(".env %q", b)
	}
	r, _ := a.TestConnection()
	if r.Text != "business date 2025-11-20" || f.calls[len(f.calls)-1][len(f.calls[len(f.calls)-1])-1] != "ping" {
		t.Errorf("ping %+v", r)
	}
}

// TestPathFixes: a missing token file is left off the command (the CLI then warns instead of
// failing); an existing one is passed; a catalogue folder without a snapshot is refused; the
// working folder is found from a folder below it.
func TestPathFixes(t *testing.T) {
	a, f, root := testApp(t)
	hasTokens := func() bool {
		for _, arg := range f.calls[len(f.calls)-1] {
			if arg == "--tokens" {
				return true
			}
		}
		return false
	}
	a.Validate("in", true, false, false)
	if hasTokens() {
		t.Error("missing token file named on the command line")
	}
	os.WriteFile(filepath.Join(root, "tokens.csv"), []byte("reservationId,last4,token\n"), 0o600)
	a.Validate("in", true, false, false)
	if !hasTokens() {
		t.Error("existing token file not passed")
	}

	p := a.Paths()
	os.MkdirAll(filepath.Join(root, "Catalogue"), 0o755)
	p.Catalogue = "Catalogue"
	if got, err := a.setPaths(p); err == nil || got.Catalogue != "" || !strings.Contains(err.Error(), "not a catalogue snapshot") {
		t.Errorf("empty catalogue folder accepted: %+v %v", got, err)
	}
	p.Catalogue, _ = filepath.Abs("../../../testdata/catalogue")
	if _, err := a.setPaths(p); err != nil {
		t.Errorf("real snapshot refused: %v", err)
	}

	os.WriteFile(filepath.Join(root, ".env"), []byte("OHIP_URL=x\n"), 0o600)
	deep := filepath.Join(root, "go", "build", "bin")
	os.MkdirAll(deep, 0o755)
	if got := FindRoot(deep); got != root {
		t.Errorf("FindRoot(%s) = %s, want %s", deep, got, root)
	}
	if lone := t.TempDir(); FindRoot(lone) != lone {
		t.Error("a folder with nothing above it is not its own root")
	}
}

// TestCopyMapping: the shared folder is copied byte for byte into runs/mapping-<name>, the app
// switches to it and its files can be edited; an existing folder with files is refused.
func TestCopyMapping(t *testing.T) {
	a, _, root := testApp(t)
	src, _ := os.ReadFile("../../../mapping/EmailTypesMapping.json")
	os.MkdirAll(filepath.Join(root, "mapping"), 0o755)
	os.WriteFile(filepath.Join(root, "mapping", "EmailTypesMapping.json"), src, 0o644)

	p, err := a.CopyMapping("uat-HRSSG")
	if err != nil || p.Mapping != filepath.Join("runs", "mapping-uat-HRSSG") {
		t.Fatalf("copy %+v %v", p, err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "runs", "mapping-uat-HRSSG", "EmailTypesMapping.json"))
	if string(got) != string(src) {
		t.Error("copy differs from the shared file")
	}
	if d, err := a.ReadMapping("EmailTypesMapping.json"); err != nil || d.ReadOnly {
		t.Errorf("working copy %+v %v", d, err)
	}
	p.Mapping = "mapping"
	a.setPaths(p)
	if _, err := a.CopyMapping("uat-HRSSG"); err == nil || !strings.Contains(err.Error(), "already has files") {
		t.Errorf("existing copy overwritten: %v", err)
	}
	if _, err := a.CopyMapping("../x"); err == nil {
		t.Error("bad name accepted")
	}
}

// TestExportCodes: the export folder goes to mapping codes as an absolute path.
func TestExportCodes(t *testing.T) {
	a, f, root := testApp(t)
	a.ExportCodes("in", false)
	last := f.calls[len(f.calls)-1]
	if n := len(last); n < 3 || last[n-3] != "mapping" || last[n-2] != "codes" || last[n-1] != filepath.Join(root, "in") {
		t.Errorf("call %v", last)
	}
}

// TestResetMapping: chosen files of a working copy lose their mappings but keep their settings
// and layout, and still load; other files stay; the shared folder is refused.
func TestResetMapping(t *testing.T) {
	a, _, root := testApp(t)
	email, _ := os.ReadFile("../../../mapping/EmailTypesMapping.json")
	lang, _ := os.ReadFile("../../../mapping/LanguageMappings.json")
	for _, dir := range []string{"mapping", "runs/mapping-copy"} {
		os.MkdirAll(filepath.Join(root, dir), 0o755)
		os.WriteFile(filepath.Join(root, dir, "EmailTypesMapping.json"), email, 0o644)
		os.WriteFile(filepath.Join(root, dir, "LanguageMappings.json"), lang, 0o644)
	}
	p := a.Paths()
	p.Mapping = "mapping"
	a.setPaths(p)
	if _, err := a.ResetMapping([]string{"EmailTypesMapping.json"}); err == nil {
		t.Error("shared folder reset")
	}
	p.Mapping = "runs/mapping-copy"
	a.setPaths(p)
	n, err := a.ResetMapping([]string{"EmailTypesMapping.json"})
	if err != nil || n != 4 {
		t.Fatalf("reset %d %v", n, err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "runs/mapping-copy/EmailTypesMapping.json"))
	want := strings.Join([]string{`{`, `  "defaultValue": "DEFAULT",`, `  "migrateAsIs": false,`, `  "collection": {}`, `}`}, "\r\n")
	if string(got) != want {
		t.Errorf("reset file %q", got)
	}
	if other, _ := os.ReadFile(filepath.Join(root, "runs/mapping-copy/LanguageMappings.json")); string(other) != string(lang) {
		t.Error("a file not chosen was changed")
	}
	if shared, _ := os.ReadFile(filepath.Join(root, "mapping/EmailTypesMapping.json")); string(shared) != string(email) {
		t.Error("the shared file was changed")
	}
	if d, err := a.ReadMapping("EmailTypesMapping.json"); err != nil || len(d.Doc.Collection) != 0 {
		t.Errorf("reset file does not load: %v", err)
	}
	if _, err := a.ResetMapping([]string{"../x.json"}); err == nil {
		t.Error("bad name accepted")
	}
}

// TestRemembered: the export folder and the paths come back on the next start; a broken state
// file gives the defaults; a catalogue path without a snapshot is dropped.
func TestRemembered(t *testing.T) {
	a, _, root := testApp(t)
	if err := a.SetExportFolder(" D:/exports/ogp "); err != nil {
		t.Fatal(err)
	}
	p := a.Paths()
	p.Mapping, p.Settings = "runs/mapping-copy", "runs/settings-HRSSG.json"
	if _, err := a.setPaths(p); err != nil {
		t.Fatal(err)
	}
	b := New(root)
	if b.ExportFolder() != "D:/exports/ogp" || b.Paths().Mapping != "runs/mapping-copy" || b.Paths().Settings != "runs/settings-HRSSG.json" {
		t.Errorf("not remembered: %q %+v", b.ExportFolder(), b.Paths())
	}
	raw, _ := os.ReadFile(filepath.Join(root, "runs", "oxi2ohip-ui.json"))
	if !strings.Contains(string(raw), `"exportFolder": "D:/exports/ogp"`) {
		t.Errorf("state file %s", raw)
	}

	// A catalogue folder that lost its snapshot is not restored.
	state := `{"exportFolder":"x","paths":{"catalogue":"gone","env":".env","mapping":"mapping","settings":"s.json","store":"runs/store.db","tokens":"tokens.csv"}}`
	os.WriteFile(filepath.Join(root, "runs", "oxi2ohip-ui.json"), []byte(state), 0o644)
	if c := New(root); c.Paths().Catalogue != "" || c.Paths().Settings != "s.json" {
		t.Errorf("stale catalogue kept: %+v", c.Paths())
	}
	os.WriteFile(filepath.Join(root, "runs", "oxi2ohip-ui.json"), []byte("{broken"), 0o644)
	if d := New(root); d.ExportFolder() != "" || d.Paths().Mapping != "mapping" {
		t.Errorf("broken state not ignored: %q %+v", d.ExportFolder(), d.Paths())
	}
}

// TestAddExportCodes: the preview lists, per file of the folder, every export V5 code the file
// does not list yet, whatever resolves it today (nothing, the same code, the default), with the
// unresolved and defaulted ones named; apply maps each as is and saves; codes the file lists,
// the exception files and files not in the folder are left out; the shared folder is refused.
func TestAddExportCodes(t *testing.T) {
	a, f, root := testApp(t)
	email, _ := os.ReadFile("../../../mapping/EmailTypesMapping.json")
	lang, _ := os.ReadFile("../../../mapping/LanguageMappings.json")
	for _, dir := range []string{"mapping", "runs/mapping-copy"} {
		os.MkdirAll(filepath.Join(root, dir), 0o755)
		os.WriteFile(filepath.Join(root, dir, "EmailTypesMapping.json"), email, 0o644)
		os.WriteFile(filepath.Join(root, dir, "LanguageMappings.json"), lang, 0o644)
	}
	f.codes = `{"EmailTypesMapping.json":[{"cloud":"","code":"FAX_MAIL","count":2},{"cloud":"EMAIL","code":"EMAIL","count":1},{"cloud":"","code":"PAGER","count":1},{"cloud":"OTA","code":"OTA","count":1,"rule":"sameCode"},{"cloud":"EMAIL","code":"OLD","count":1,"rule":"default"}],
		"LanguageMappings.json":[{"cloud":"","code":"ZZ","count":1}],"MissingMapping.json":[{"cloud":"","code":"Q","count":1}],
		"HotelPreferencesPairMapping.json":[{"cloud":"","code":"SPE|NS","count":1}]}` // pairs are exceptions: never added

	p := a.Paths()
	p.Mapping = "mapping"
	a.setPaths(p)
	if _, err := a.AddExportCodes("in", false, true); err == nil {
		t.Error("shared folder changed")
	}
	p.Mapping = "runs/mapping-copy"
	a.setPaths(p)
	preview, err := a.AddExportCodes("in", false, false)
	if err != nil || len(preview) != 2 || preview[0].File != "EmailTypesMapping.json" || strings.Join(preview[0].Codes, ",") != "FAX_MAIL,OTA,OLD" ||
		strings.Join(preview[0].Unresolved, ",") != "FAX_MAIL" || strings.Join(preview[0].Defaulted, ",") != "OLD" ||
		preview[1].File != "LanguageMappings.json" || strings.Join(preview[1].Codes, ",") != "ZZ" {
		t.Fatalf("preview %+v %v", preview, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "runs/mapping-copy/EmailTypesMapping.json")); string(b) != string(email) {
		t.Error("preview wrote a file")
	}
	if _, err := a.AddExportCodes("in", false, true); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(filepath.Join(root, "runs/mapping-copy"))
	if err != nil || len(set.Problems) > 0 {
		t.Fatalf("load after add: %v %v", err, set.Problems)
	}
	if c := set.File("EmailTypesMapping").Collection; strings.Join(c["FAX_MAIL"], ",") != "FAX_MAIL" || strings.Join(c["OTA"], ",") != "OTA" || strings.Join(c["OLD"], ",") != "OLD" {
		t.Errorf("email %v", set.File("EmailTypesMapping").Collection)
	}
	if got := set.File("LanguageMappings").Collection["ZZ"]; strings.Join(got, ",") != "ZZ" {
		t.Errorf("language %v", got)
	}
	if again, _ := a.AddExportCodes("in", false, false); len(again) != 0 {
		t.Errorf("codes found again after adding: %+v", again)
	}
}

// TestFolderFiles: XML files are counted at the top level, or with subfolders (never Success /
// Failed / Pending); other files and a missing folder not.
func TestFolderFiles(t *testing.T) {
	a, _, root := testApp(t)
	os.MkdirAll(filepath.Join(root, "in", "sub"), 0o755)
	os.WriteFile(filepath.Join(root, "in", "sub", "b.XML"), []byte("<x/>"), 0o644)
	os.WriteFile(filepath.Join(root, "in", "notes.txt"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(root, "in", "Success"), 0o755)
	os.WriteFile(filepath.Join(root, "in", "Success", "old.xml"), []byte("<x/>"), 0o644)
	if n, err := a.FolderFiles("in", true); err != nil || n != 2 {
		t.Errorf("with subfolders %d %v", n, err)
	}
	if n, _ := a.FolderFiles("in", false); n != 1 {
		t.Errorf("top level %d", n)
	}
	if _, err := a.FolderFiles("nowhere", false); err == nil {
		t.Error("missing folder counted")
	}
}

// TestLineWriterConcurrent: workers logging at the same moment (a post) lose and break no line.
func TestLineWriterConcurrent(t *testing.T) {
	var emitted sync.Mutex
	n := 0
	w := &lineWriter{emit: func(string) { emitted.Lock(); n++; emitted.Unlock() }}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				fmt.Fprintf(w, "worker %d line %d\n", g, i)
			}
		}(g)
	}
	wg.Wait()
	w.flush()
	if len(w.lines) != 2400 || n != 2400 {
		t.Fatalf("%d lines, %d emitted", len(w.lines), n)
	}
	for _, l := range w.lines {
		if !strings.HasPrefix(l, "worker ") || strings.Count(l, "line") != 1 {
			t.Fatalf("broken line %q", l)
		}
	}
}

// TestCommandPanic: a panicking command gives an error result; the app keeps running.
func TestCommandPanic(t *testing.T) {
	a, _, _ := testApp(t)
	a.run = func(context.Context, []string, io.Writer, io.Writer) int { panic("boom") }
	r, err := a.Validate("in", true, false, false)
	if err != nil || r.ExitCode != 2 || !strings.Contains(strings.Join(r.Log, " "), "internal error: boom") {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := a.Validate("in", true, false, false); err != nil && strings.Contains(err.Error(), "another task") {
		t.Error("busy flag left set after a panic")
	}
}

// TestMoveFiles: files directly in the folder go to the sort folder, a name already there gets
// -2, nothing is overwritten; other targets and files outside the folder are refused; the Post
// gate counts the top-level files only (what post reads).
func TestMoveFiles(t *testing.T) {
	a, f, root := testApp(t)
	in := filepath.Join(root, "in")
	os.WriteFile(filepath.Join(in, "b.xml"), []byte("<b/>"), 0o644)
	os.MkdirAll(filepath.Join(in, "Success"), 0o755)
	os.WriteFile(filepath.Join(in, "Success", "a.xml"), []byte("<old/>"), 0o644)

	moved, err := a.MoveFiles("in", []string{filepath.Join(in, "a.xml"), filepath.Join(in, "b.xml")}, "success")
	if err != nil || len(moved) != 2 || filepath.Base(moved[0]) != "a-2.xml" || filepath.Base(moved[1]) != "b.xml" {
		t.Fatalf("moved %v %v", moved, err)
	}
	if b, _ := os.ReadFile(filepath.Join(in, "Success", "a.xml")); string(b) != "<old/>" {
		t.Error("a file in Success was overwritten")
	}
	if _, err := a.MoveFiles("in", []string{filepath.Join(in, "x.xml")}, "Archive"); err == nil {
		t.Error("other target accepted")
	}
	if _, err := a.MoveFiles("in", []string{filepath.Join(root, "settings.json")}, "Pending"); err == nil {
		t.Error("file outside the folder moved")
	}

	// The gate: a clean validate and dry run, then a file appears in a subfolder: still open
	// (post does not read it); one appears at the top: closed.
	os.WriteFile(filepath.Join(in, "c.xml"), []byte("<c/>"), 0o644)
	f.issues = `[]`
	a.Validate("in", false, false, false)
	a.DryRun("in", PostChoice{})
	os.MkdirAll(filepath.Join(in, "Backup"), 0o755)
	os.WriteFile(filepath.Join(in, "Backup", "d.xml"), []byte("<d/>"), 0o644)
	if g := a.PostGate("in"); g.Reason != "" {
		t.Errorf("a subfolder file closed the gate: %+v", g)
	}
	os.WriteFile(filepath.Join(in, "e.xml"), []byte("<e/>"), 0o644)
	if g := a.PostGate("in"); g.Reason == "" {
		t.Error("a new top-level file kept the gate open")
	}
}

// TestRunFiles: the outcome of each file is read from the run folder.
func TestRunFiles(t *testing.T) {
	a, _, root := testApp(t)
	os.MkdirAll(filepath.Join(root, "runs", "r1"), 0o755)
	os.WriteFile(filepath.Join(root, "runs", "r1", "files.json"), []byte(`{"D:/x/a.xml":"Success","D:/x/b.xml":"Pending"}`), 0o644)
	got, err := a.RunFiles(filepath.Join("runs", "r1"))
	if err != nil || got["D:/x/a.xml"] != "Success" || got["D:/x/b.xml"] != "Pending" {
		t.Errorf("%v %v", got, err)
	}
}

// TestMoveFilesEmpty: nothing to move gives an empty list (the page reads its length), not nil.
func TestMoveFilesEmpty(t *testing.T) {
	a, _, _ := testApp(t)
	moved, err := a.MoveFiles("in", nil, "Success")
	if err != nil || moved == nil || len(moved) != 0 {
		t.Errorf("%#v %v", moved, err)
	}
}

// TestRunProblems: the problems of a run are read from its folder as they are.
func TestRunProblems(t *testing.T) {
	a, _, root := testApp(t)
	os.MkdirAll(filepath.Join(root, "runs", "r2"), 0o755)
	os.WriteFile(filepath.Join(root, "runs", "r2", "problems.json"), []byte(`[{"severity":"warning","srcId":"1509904","problem":"waits"}]`), 0o644)
	got, err := a.RunProblems(filepath.Join("runs", "r2"))
	if err != nil || !strings.Contains(got, "1509904") {
		t.Errorf("%s %v", got, err)
	}
	if _, err := a.RunProblems("nowhere"); err == nil {
		t.Error("missing run folder read")
	}
}

// TestMappingFilesNotInCloud: with a catalogue snapshot, a cloud code that has V5 codes but is
// missing from the cloud list is counted; one without V5 codes is not; a file without a cloud
// list is not checked. CloudFound counts only the codes in the cloud list (every code when there
// is no list).
func TestMappingFilesNotInCloud(t *testing.T) {
	a, _, root := testApp(t)
	cat := filepath.Join(root, "catalogue")
	os.MkdirAll(cat, 0o755)
	src, _ := filepath.Glob("../../../testdata/catalogue/*.json")
	for _, f := range src {
		b, _ := os.ReadFile(f)
		os.WriteFile(filepath.Join(cat, filepath.Base(f)), b, 0o644)
	}
	os.WriteFile(filepath.Join(cat, "marketCodes.json"), []byte(`{"items": [{"code": "LEI", "description": ""}], "list": "marketCodes", "source": "cloud"}`), 0o644)
	dir := filepath.Join(root, "runs", "mapping-x")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "MarketCodesMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"LEI":["L"],"GONE":["X"],"EMPTY":[]}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "BookingMediumMapping.json"), []byte(`{"defaultValue":"DEFAULT","migrateAsIs":false,"collection":{"WEB":["W"]}}`), 0o644)
	p := a.Paths()
	p.Mapping, p.Catalogue = "runs/mapping-x", "catalogue"
	if _, err := a.setPaths(p); err != nil {
		t.Fatal(err)
	}
	files, err := a.MappingFiles()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]MappingFile{}
	for _, f := range files {
		got[f.Name] = f
	}
	if m := got["MarketCodesMapping.json"]; !m.CloudChecked || m.NotInCloud != 1 || m.CloudCodes != 3 || m.CloudFound != 1 {
		t.Errorf("market codes %+v", m)
	}
	// Listed holds the V5 codes of every row, the Not found one too (X): the Map step counts a
	// listed code by its row only, never again as an export code that does not resolve.
	if l := got["MarketCodesMapping.json"].Listed; !slices.Equal(slices.Sorted(slices.Values(l)), []string{"L", "X"}) {
		t.Errorf("market codes listed %v, want [L X]", l)
	}
	if b := got["BookingMediumMapping.json"]; b.CloudChecked || b.NotInCloud != 0 || b.CloudFound != 1 {
		t.Errorf("booking medium %+v", b)
	}
}

// TestMappingFilesExcludedNotCounted: a row of only excluded V5 codes (mapping.Excluded:
// GuaranteeCodesMapping CHECKED IN) to a code outside the cloud list is never counted Not found,
// as `mapping check` (phase 29f); a row that also holds another code still is. The file lists its
// excluded codes for the Mapping screen.
func TestMappingFilesExcludedNotCounted(t *testing.T) {
	a, _, root := testApp(t)
	cat := filepath.Join(root, "catalogue")
	os.MkdirAll(cat, 0o755)
	src, _ := filepath.Glob("../../../testdata/catalogue/*.json")
	for _, f := range src {
		b, _ := os.ReadFile(f)
		os.WriteFile(filepath.Join(cat, filepath.Base(f)), b, 0o644)
	}
	os.WriteFile(filepath.Join(cat, "guaranteeCodes.json"), []byte(`{"items": [{"code": "GG", "description": ""}], "list": "guaranteeCodes", "source": "cloud"}`), 0o644)
	dir := filepath.Join(root, "runs", "mapping-x")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "GuaranteeCodesMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"GG":["GG"],"CHECKED IN":["CHECKED IN"]}}`), 0o644)
	p := a.Paths()
	p.Mapping, p.Catalogue = "runs/mapping-x", "catalogue"
	if _, err := a.setPaths(p); err != nil {
		t.Fatal(err)
	}
	count := func() MappingFile {
		files, err := a.MappingFiles()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if f.Name == "GuaranteeCodesMapping.json" {
				return f
			}
		}
		t.Fatal("no GuaranteeCodesMapping.json")
		return MappingFile{}
	}
	if g := count(); !g.CloudChecked || g.NotInCloud != 0 || len(g.Excluded) != 1 || g.Excluded[0] != "CHECKED IN" {
		t.Errorf("only excluded: %+v", g)
	}
	os.WriteFile(filepath.Join(dir, "GuaranteeCodesMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"GG":["GG"],"CHECKED IN":["CHECKED IN","XX"]}}`), 0o644)
	if g := count(); g.NotInCloud != 1 {
		t.Errorf("excluded with another code: %+v", g)
	}
}

// TestMappingTemplateRealCodes: Mapped to in the template holds only codes of the block's
// OPERA Cloud list; a generated code that is not in it is left empty (Check mapping: TBA), and
// so is a default value not in it ("DEFAULT"). A file without a cloud list keeps its codes.
func TestMappingTemplateRealCodes(t *testing.T) {
	a, _, root := testApp(t)
	cat := filepath.Join(root, "catalogue")
	os.MkdirAll(cat, 0o755)
	src, _ := filepath.Glob("../../../testdata/catalogue/*.json")
	for _, f := range src {
		b, _ := os.ReadFile(f)
		os.WriteFile(filepath.Join(cat, filepath.Base(f)), b, 0o644)
	}
	os.WriteFile(filepath.Join(cat, "marketCodes.json"), []byte(`{"items": [{"code": "LEI", "description": "Leisure"}], "list": "marketCodes", "source": "cloud"}`), 0o644)
	dir := filepath.Join(root, "runs", "mapping-x")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "MarketCodesMapping.json"), []byte(`{"defaultValue":"DEFAULT","migrateAsIs":false,"collection":{"LEI":["L"],"GONE":["X","GONE"]}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "BookingMediumMapping.json"), []byte(`{"defaultValue":"DEFAULT","migrateAsIs":false,"collection":{"WEB":["W"]}}`), 0o644)
	p := a.Paths()
	p.Mapping, p.Catalogue = "runs/mapping-x", "catalogue"
	if _, err := a.setPaths(p); err != nil {
		t.Fatal(err)
	}
	path, err := a.CreateMappingTemplate(filepath.Join(root, "runs/template"), []string{"MarketCodesMapping.json", "BookingMediumMapping.json"}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	blocks, problems, err := excelmap.Read(bytes.NewReader(data))
	if err != nil || len(problems) > 0 {
		t.Fatalf("read %v %v", problems, err)
	}
	got := map[string]string{} // file/V5 -> Mapped to, file -> default value
	for _, b := range blocks {
		got[b.File] = b.Default
		for _, r := range b.Rows {
			got[b.File+"/"+r.V5] = r.MappedTo
		}
	}
	want := map[string]string{"MarketCodesMapping/L": "LEI", "MarketCodesMapping/X": "", "MarketCodesMapping/GONE": "", "BookingMediumMapping/W": "WEB",
		"MarketCodesMapping": "", "BookingMediumMapping": "DEFAULT"}
	if !maps.Equal(got, want) {
		t.Errorf("Mapped to %v, want %v", got, want)
	}
}

// TestMappingExcel: the template lists each file's codes; a filled workbook imports back
// (preview first, then apply): a changed Mapped to moves the code, an empty one means the same
// code, the default value is taken, codes the workbook does not list stay; the pair file is
// created and keeps ToGroup in step; the shared folder is refused.
func TestMappingExcel(t *testing.T) {
	a, _, root := testApp(t)
	dir := filepath.Join(root, "runs/mapping-copy")
	os.MkdirAll(dir, 0o755)
	for _, n := range []string{"LanguageMappings.json", "HotelPreferencesToGroupMapping.json"} {
		b, _ := os.ReadFile("../../../mapping/" + n)
		os.WriteFile(filepath.Join(dir, n), b, 0o644)
	}
	p := a.Paths()
	p.Mapping = "runs/mapping-copy"
	a.setPaths(p)
	book := filepath.Join(root, "runs/template")
	if _, err := a.CreateMappingTemplate(book, nil, "", false); err == nil {
		t.Error("a template without mapping files")
	}
	path, err := a.CreateMappingTemplate(book, []string{"LanguageMappings.json", mapping.PreferencePairFile + ".json", mapping.PreferenceToGroupFile + ".json"}, "", false)
	if err != nil || path != book+".xlsm" {
		t.Fatalf("template %q %v", path, err)
	}

	// The hotel fills it: RU goes to EN, ZZ is new (empty Mapped to: same code), a pair is added.
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	blocks := map[string]int{} // file -> its Old Code column
	rows, _ := f.GetRows(excelmap.Sheet)
	for c, v := range rows[5] {
		if name, _, _ := strings.Cut(v, " "); name != "" {
			blocks[name] = c + 1
		}
	}
	if _, ok := blocks[mapping.PreferenceToGroupFile]; ok || blocks["LanguageMappings"] == 0 || blocks[mapping.PreferencePairFile] == 0 {
		t.Fatalf("blocks %v", blocks)
	}
	at := func(col, row int) string { n, _ := excelize.CoordinatesToCellName(col, row); return n }
	lc := blocks["LanguageMappings"]
	for r := 11; r < 30; r++ {
		if v, _ := f.GetCellValue(excelmap.Sheet, at(lc, r)); v == "RU" {
			f.SetCellStr(excelmap.Sheet, at(lc+2, r), "EN")
		} else if v == "" {
			f.SetCellStr(excelmap.Sheet, at(lc, r), "ZZ")
			break
		}
	}
	f.SetCellStr(excelmap.Sheet, at(lc+2, 7), "E") // default value
	pc := blocks[mapping.PreferencePairFile]
	f.SetCellStr(excelmap.Sheet, at(pc, 11), "SPE|NS")
	f.SetCellStr(excelmap.Sheet, at(pc+2, 11), "SMOKING|NS")
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}

	preview, err := a.ImportMappingExcel(path, false)
	if err != nil || len(preview.Problems) > 0 || len(preview.Changes) != 2 || len(preview.Files) != 2 {
		t.Fatalf("preview %+v %v", preview, err)
	}
	lang := preview.Changes[1]
	if preview.Changes[0].File != mapping.PreferencePairFile+".json" || preview.Changes[0].Added != 1 ||
		lang.File != "LanguageMappings.json" || lang.Added != 1 || lang.Changed != 1 || !lang.DefaultChanged || lang.Same == 0 {
		t.Errorf("changes %+v", preview.Changes)
	}
	if _, err := os.Stat(filepath.Join(dir, mapping.PreferencePairFile+".json")); err == nil {
		t.Error("the preview wrote a file")
	}
	if _, err := a.ImportMappingExcel(path, true); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(dir)
	if err != nil || len(set.Problems) > 0 {
		t.Fatal(err, set.Problems)
	}
	l := set.File("LanguageMappings")
	if l.DefaultValue != "E" || !slices.Contains(l.Collection["EN"], "RU") || slices.Contains(l.Collection["E"], "RU") || strings.Join(l.Collection["ZZ"], ",") != "ZZ" || strings.Join(l.Collection["AR"], ",") != "AR" {
		t.Errorf("language after import %+v", l)
	}
	if !slices.Contains(set.File(mapping.PreferenceToGroupFile).Collection["SMOKING"], "NS") {
		t.Error("ToGroup not kept in step with the imported pair")
	}
	if again, _ := a.ImportMappingExcel(path, false); len(again.Changes) != 0 {
		t.Errorf("import again changes %+v", again.Changes)
	}

	p.Mapping = "mapping"
	os.MkdirAll(filepath.Join(root, "mapping"), 0o755)
	a.setPaths(p)
	if _, err := a.ImportMappingExcel(path, true); err == nil {
		t.Error("imported into the shared folder")
	}
}

// TestAIConnection: the connection is saved with the app state; an unknown provider is refused;
// without AI_API_KEY the Claude API asks for it; the key is write-only (only "set" is shown).
func TestAIConnection(t *testing.T) {
	a, _, root := testApp(t)
	if _, err := a.SetAI(AISettings{Provider: "gpt"}); err == nil {
		t.Error("unknown provider accepted")
	}
	st, err := a.SetAI(AISettings{Provider: ProviderClaudeAPI, Model: " claude-sonnet-5-5 "})
	if err != nil || st.Model != "claude-sonnet-5-5" || st.KeySet {
		t.Fatalf("status %+v %v", st, err)
	}
	if err := a.AIAsk("hello"); err == nil || !strings.Contains(err.Error(), "AI_API_KEY") {
		t.Errorf("ask without a key: %v", err)
	}
	if _, err := a.SaveEnv(map[string]string{"AI_API_KEY": "sk-ant-test-secret"}); err != nil {
		t.Fatal(err)
	}
	st, _ = a.AIStatus()
	if b, _ := json.Marshal(st); !st.KeySet || strings.Contains(string(b), "sk-ant-test-secret") {
		t.Errorf("key status %s", b)
	}
	b := New(root)
	if st, _ := b.AIStatus(); st.Model != "claude-sonnet-5-5" || st.Provider != ProviderClaudeAPI {
		t.Errorf("not remembered: %+v", st)
	}
}

// TestXMLAccessCode: a wrong code is refused; the right one unlocks XML access, which is saved
// and reaches the tools; Lock turns it off.
func TestXMLAccessCode(t *testing.T) {
	old := xmlAccessHash
	defer func() { xmlAccessHash = old }()
	sum := sha256.Sum256([]byte("test-code-1"))
	xmlAccessHash = hex.EncodeToString(sum[:]) // the real code is not in the source, not even here
	a, _, root := testApp(t)
	if _, err := a.AIUnlockXML("12345678"); err == nil {
		t.Error("a wrong code unlocked XML access")
	}
	if a.toolEnv().XMLAccess {
		t.Fatal("XML access on by default")
	}
	st, err := a.AIUnlockXML(" test-code-1 ")
	if err != nil || !st.XMLAccess || !a.toolEnv().XMLAccess {
		t.Fatalf("unlock: %+v %v", st, err)
	}
	if b := New(root); !b.toolEnv().XMLAccess {
		t.Error("XML access not remembered")
	}
	if _, err := a.SetAI(AISettings{Provider: ProviderClaudeAPI}); err != nil || !a.toolEnv().XMLAccess {
		t.Error("saving the connection turned XML access off")
	}
	if st, err := a.AIUnlockXML("wrong"); err == nil || st.XMLAccess || a.toolEnv().XMLAccess {
		t.Error("a wrong code left XML access on")
	}
	if _, err := a.AIUnlockXML("test-code-1"); err != nil || !a.toolEnv().XMLAccess {
		t.Fatal("unlock again")
	}
	if st, _ := a.setXMLAccess(false); st.XMLAccess || a.toolEnv().XMLAccess {
		t.Error("lock did not turn XML access off")
	}
}

// fakeConversation is an agent provider whose conversation can be handed over.
type fakeConversation struct{ state, restored json.RawMessage }

func (f *fakeConversation) Ask(context.Context, string, func(agent.Event)) error { return nil }
func (f *fakeConversation) State() (json.RawMessage, error)                      { return f.state, nil }
func (f *fakeConversation) Restore(b json.RawMessage) error                      { f.restored = b; return nil }

// TestAIHandoff: ⤢ hands the conversation to the assistant's own window (masked, in a file only
// that window takes, deleted once read) and the panel says it is away; a handover is refused
// while an answer is written; closing that window leaves the conversation for the main window,
// which takes it back; the chat comes back from the transcript.
func TestAIHandoff(t *testing.T) {
	a, _, root := testApp(t)
	var started [][]string
	open := map[string]bool{}
	fake := func(app *App) {
		app.ai.start = func(args ...string) error { started = append(started, args); return nil }
		app.ai.running = func(id string) bool { return open[id] }
	}
	fake(a)
	// A real session name: a date and time, which passes the card-number check by itself.
	const session = "20261025-141106"
	a.ai.session = session
	a.ai.provider = &fakeConversation{state: json.RawMessage(`{"n":12345678901234567890,"q":"card 4111 1111 1111 1111"}`)}

	a.ai.busy = true
	if err := a.AIPopOut(); err == nil || len(started) > 0 {
		t.Fatal("handed over while answering")
	}
	a.ai.busy = false
	if err := a.AIPopOut(); err != nil || len(started) != 1 || started[0][0] != ModeAssistant {
		t.Fatalf("pop out: %v %v", err, started)
	}
	b, _ := os.ReadFile(a.handoffPath())
	if strings.Contains(string(b), "4111 1111 1111 1111") || !strings.Contains(string(b), "****1111") {
		t.Errorf("handoff file not masked: %s", b)
	}
	if st, _ := a.AIStatus(); !st.Away {
		t.Error("the panel does not say the assistant is away")
	}
	if err := a.AIAsk("hello"); err == nil || !strings.Contains(err.Error(), "own window") {
		t.Errorf("asked in the panel while away: %v", err)
	}
	if ok, _ := a.takeOver(false); ok {
		t.Fatal("the main window took a conversation meant for the assistant window")
	}

	w := New(root)
	SetMode(w, ModeAssistant)
	fake(w)
	if ok, err := w.takeOver(false); !ok || err != nil || w.ai.session != session || !strings.Contains(string(w.ai.restore), "****1111") || !strings.Contains(string(w.ai.restore), `"n":12345678901234567890`) {
		t.Fatalf("take over: %v %v %q %s", ok, err, w.ai.session, w.ai.restore)
	}
	if _, err := os.Stat(a.handoffPath()); err == nil {
		t.Error("handoff file left after it was read")
	}
	logDir := filepath.Join(root, "runs", "ai", session)
	os.MkdirAll(logDir, 0o755)
	os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(strings.Join([]string{
		`{"at":"x","event":{"kind":"question","text":"which files?"}}`,
		`{"at":"x","event":{"kind":"tool_call","tool":"list_mapping_files","input":"{}"}}`,
		`{"at":"x","event":{"kind":"tool_result","text":"[a.json]"}}`,
		`{"at":"x","event":{"kind":"text","text":"One "}}`,
		`{"at":"x","event":{"kind":"text","text":"file."}}`,
		`{"at":"x","event":{"kind":"done"}}`,
		`{"at":"x","event":{"kind":"xml_change_applied","file":"f"}}`,
	}, "\n")), 0o644)
	chat, _ := w.AIChat()
	if len(chat) != 2 || chat[0].Role != "user" || chat[0].Text != "which files?" || chat[1].Text != "One file." || len(chat[1].Steps) != 2 {
		t.Errorf("chat %+v", chat)
	}

	// Closed with ×: the main window is open, so it is told quietly.
	open[MainLockID] = true
	started = nil
	DockOnClose(w)
	if len(started) != 1 || !slices.Equal(started[0], []string{ArgDock, ArgDockQuiet}) {
		t.Fatalf("dock on close: %v", started)
	}
	DockOnClose(w) // already handed back: nothing more
	if len(started) != 1 {
		t.Error("handed back twice")
	}
	if got, err := a.AIReclaim(); got != "back" || err != nil || a.ai.session != session || a.ai.away {
		t.Fatalf("reclaim: %q %v %q away=%v", got, err, a.ai.session, a.ai.away)
	}

	// Away again; the assistant window is open: it is asked to come back. Gone: a new conversation.
	a.AIPopOut()
	w.takeOver(false)
	open[AssistantLockID] = true
	started = nil
	if got, _ := a.AIReclaim(); got != "asked" || len(started) != 1 || !slices.Equal(started[0], []string{ModeAssistant, ArgDock}) {
		t.Fatalf("reclaim from an open window: %q %v", got, started)
	}
	open[AssistantLockID] = false
	if got, _ := a.AIReclaim(); got != "new" || a.ai.away {
		t.Errorf("reclaim with the window gone: %q away=%v", got, a.ai.away)
	}

	// A window that could not start: the conversation stays.
	a.ai.session, a.ai.provider = "s2", &fakeConversation{state: json.RawMessage(`"x"`)}
	a.ai.start = func(...string) error { return fmt.Errorf("no exe") }
	if err := a.AIPopOut(); err == nil || a.ai.away || a.ai.session != "s2" || string(a.ai.restore) != `"x"` {
		t.Errorf("failed pop out: %v away=%v %q %s", err, a.ai.away, a.ai.session, a.ai.restore)
	}
}

// TestValidateSort (decisions.md 2026-10-25): the Post gate opens only when every file of the
// folder is Ready, after the Failed and Ignore files are moved out, or forced, which keeps
// them and lets the dry run have errors. Subfolders, or an error that names no file, never
// open it.
func TestValidateSort(t *testing.T) {
	a, f, root := testApp(t)
	in := filepath.Join(root, "in")
	for _, n := range []string{"b.xml", "c.xml"} {
		os.WriteFile(filepath.Join(in, n), []byte("<"+n+"/>"), 0o644)
	}
	path := func(n string) string { return filepath.ToSlash(filepath.Join(in, n)) }
	all, _ := json.Marshal(map[string]string{path("a.xml"): "Ready", path("b.xml"): "Failed", path("c.xml"): "Ignore"})
	f.issues, f.files = `[{"severity":"error","file":"b.xml","problem":"x"}]`, string(all)

	r, err := a.Validate("in", false, false, false)
	if g := a.PostGate("in"); err != nil || len(r.Files) != 3 || r.Files[path("b.xml")] != "Failed" || g.Validated {
		t.Fatalf("files %v, gate %+v, %v", r.Files, g, err)
	}
	if !slices.Contains(f.calls[len(f.calls)-1], "--files") {
		t.Errorf("validate without --files: %v", f.calls[len(f.calls)-1])
	}
	if left, _ := filepath.Glob(filepath.Join(root, "runs", "validate-files-*.json")); len(left) != 0 {
		t.Errorf("outcome file left behind: %v", left)
	}

	// Forced: kept for the post; the dry run's errors are those of the kept files.
	a.Validate("in", false, false, true)
	f.errors = 1
	a.DryRun("in", PostChoice{})
	if g := a.PostGate("in"); !g.Validated || !g.Forced || !g.DryRun || g.Reason != "" {
		t.Errorf("forced gate %+v", g)
	}

	// Sorted: the Failed and Ignore files moved out. Files that leave do not close the gate
	// (2026-11-10): what is left was checked as it is. Validated again, it is no longer forced.
	a.MoveFiles("in", []string{path("b.xml")}, "Failed")
	a.MoveFiles("in", []string{path("c.xml")}, "Ignore")
	if g := a.PostGate("in"); g.Reason != "" {
		t.Errorf("moving files out closed the gate: %+v", g)
	}
	f.issues, f.files, f.errors = `[]`, "", 0
	a.Validate("in", false, false, false)
	if g := a.PostGate("in"); !g.Validated || g.Forced {
		t.Errorf("sorted gate %+v", g)
	}
	f.errors = 1
	a.DryRun("in", PostChoice{})
	if g := a.PostGate("in"); g.DryRun {
		t.Error("a dry run with errors opened an unforced gate")
	}

	a.Validate("in", false, true, true)
	if g := a.PostGate("in"); g.Validated {
		t.Error("a validate with subfolders opened the gate")
	}
	f.issues, f.files = `[{"severity":"error","problem":"not enough rooms"}]`, "{}"
	if r, _ := a.Validate("in", false, false, true); len(r.Files) != 0 || a.PostGate("in").Validated {
		t.Errorf("an error without a file: files %v, gate %+v", r.Files, a.PostGate("in"))
	}
}

// TestNewCodesWarning: the import warns, once per block, about codes of the "List of new codes"
// column that the saved OPERA Cloud list lacks (user, 2026-11-21); nothing when every code is
// known or the snapshot has no list for the block.
func TestNewCodesWarning(t *testing.T) {
	dir := t.TempDir()
	src, _ := filepath.Glob("../../../testdata/catalogue/*.json")
	for _, f := range src {
		b, _ := os.ReadFile(f)
		os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "marketCodes.json"), []byte(`{"items": [{"code": "LEI", "description": ""}], "list": "marketCodes", "source": "cloud"}`), 0o644)
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	b := excelmap.Block{File: "MarketCodesMapping", Cloud: []excelmap.Code{{Code: "LEI", Cell: "F11"}, {Code: "NEW1", Cell: "F12"}, {Code: "NEW2", Cell: "F13"}}}
	w, ok := newCodesWarning(cat, b)
	if !ok || w.Cell != "F12" || w.File != "MarketCodesMapping" || w.Problem != "List of new codes: 2 codes not in OPERA Cloud (NEW1, NEW2)" {
		t.Errorf("warning %+v %v", w, ok)
	}
	b.Cloud = b.Cloud[:1]
	if w, ok := newCodesWarning(cat, b); ok {
		t.Errorf("every code known, got %+v", w)
	}
	if w, ok := newCodesWarning(cat, excelmap.Block{File: "HotelPreferencesPairMapping", Cloud: []excelmap.Code{{Code: "XX"}}}); ok {
		t.Errorf("no list in the snapshot, got %+v", w)
	}
	if _, ok := newCodesWarning(nil, b); ok {
		t.Error("no snapshot, got a warning")
	}
}

// TestMoveFileGroups (phase 32a): the four groups of a post are sorted in one call, each as
// MoveFiles would; an empty group gives an empty list, and a bad target stops with an error.
func TestMoveFileGroups(t *testing.T) {
	a, _, root := testApp(t)
	in := filepath.Join(root, "in")
	os.WriteFile(filepath.Join(in, "b.xml"), []byte("<b/>"), 0o644)
	os.WriteFile(filepath.Join(in, "c.xml"), []byte("<c/>"), 0o644)
	got, err := a.MoveFileGroups("in", map[string][]string{
		"Success": {filepath.Join(in, "a.xml"), filepath.Join(in, "b.xml")},
		"Failed":  {filepath.Join(in, "c.xml")},
		"Ignore":  nil,
		"UPDATE":  {},
	})
	if err != nil || len(got["Success"]) != 2 || len(got["Failed"]) != 1 || got["Ignore"] == nil || len(got["UPDATE"]) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(in, "Failed", "c.xml")); err != nil {
		t.Error("c.xml not in Failed")
	}
	if _, err := a.MoveFileGroups("in", map[string][]string{"Archive": {filepath.Join(in, "x.xml")}}); err == nil {
		t.Error("other target accepted")
	}
}
