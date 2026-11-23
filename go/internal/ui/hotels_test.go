package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
)

// sentinel stands for a secret: it is in the legacy .env and token file and must never reach
// a state file, a screen or a new hotel.
const sentinel = "S3CRET-SENTINEL-4242"

// legacySetup builds a working folder as it was before 20b: a .env that would not even parse
// (so a copy that read it would fail), a token file, settings, a working mapping copy, a job
// store with AI sessions and the old state file.
func legacySetup(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".env", "OHIP_CLIENT_SECRET="+sentinel+"\nthis line is not KEY=VALUE \"unclosed\n")
	write("tokens.csv", "reservationId,last4,token\n1,1111,"+sentinel+"\n")
	write("settings.json", `{"workers":2}`)
	write("mapping/RoomTypes.json", `{"defaultValue":"","migrateAsIs":false,"collection":{"SHARED":["S"]}}`)
	write("runs/NewMapping/RoomTypes.json", `{"defaultValue":"","migrateAsIs":false,"collection":{"KING":["K"]}}`)
	write("runs/NewMapping/notes.txt", "not a mapping file")
	write("runs/store.db", "store bytes")
	write("runs/ai/s1/transcript.jsonl", `{"event":"hi"}`)
	write("runs/ai/handoff.json", `{"session":"s1"}`)
	write("runs/20261010-163729/report.csv", "old run")
	write("in/a.xml", "<x/>")
	write("runs/oxi2ohip-ui.json", `{"exportFolder":"in","paths":{"env":".env","settings":"settings.json",`+
		`"mapping":"runs/NewMapping","store":"runs/store.db","tokens":"tokens.csv"},"utility":{"ar-ledger":"ar.csv"},`+
		`"updateChanged":true,"newLayout":true,"group":"utilities"}`)
	return root
}

// hotelsApp starts the app on a legacy setup with hotel workspaces on (as main does).
func hotelsApp(t *testing.T, root string) (*App, *fakeCLI) {
	t.Helper()
	a := New(root)
	f := &fakeCLI{issues: `[]`}
	a.run = f.run
	a.ai.running = func(string) bool { return false }
	if err := SetupHotels(a); err != nil {
		t.Fatal(err)
	}
	return a, f
}

// hotelIn makes the export folder in inside the hotel folder key (phase 20v: an export folder
// is a subfolder of the hotel's folder) with one XML file, and returns it relative to root.
func hotelIn(t *testing.T, root, key string) string {
	t.Helper()
	rel := filepath.Join(hotelsDir, key, "in")
	if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, rel, "a.xml"), []byte("<x/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	return rel
}

// tree hashes every file under root except hotels/.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() && rel == hotelsDir {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			s := sha256.Sum256(b)
			out[filepath.ToSlash(rel)] = hex.EncodeToString(s[:])
		}
		return nil
	})
	return out
}

// noSentinel fails when the secret appears in any file under dir except the given ones.
func noSentinel(t *testing.T, dir string, except ...string) {
	t.Helper()
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || slices.Contains(except, p) {
			return err
		}
		if b, _ := os.ReadFile(p); strings.Contains(string(b), sentinel) {
			t.Errorf("secret found in %s", p)
		}
		return nil
	})
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeSnapshot(t *testing.T, dir string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	for _, name := range catalogue.ListNames() {
		b := `{"items":[],"list":"` + name + `","source":"` + catalogue.SourceCloud + `"}`
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestLegacyCopy: the first start copies the setup into hotels/HRSSG-UAT and selects it; the
// originals (old state file included) are unchanged; the .env and token file are copied byte
// for byte although the .env does not parse; the secret reaches no state file and no screen;
// a later start copies nothing again.
func TestLegacyCopy(t *testing.T) {
	root := legacySetup(t)
	before := tree(t, root)
	a, _ := hotelsApp(t, root)
	if after := tree(t, root); mustJSON(t, after) != mustJSON(t, before) {
		t.Errorf("originals changed:\nbefore %v\nafter  %v", before, after)
	}
	dir := filepath.Join(root, hotelsDir, "HRSSG-UAT")
	for from, to := range map[string]string{".env": ".env", "tokens.csv": "tokens.csv", "settings.json": "settings.json",
		"runs/store.db": "store/store.db", "runs/NewMapping/RoomTypes.json": "mapping/RoomTypes.json",
		"runs/ai/s1/transcript.jsonl": "runs/ai/s1/transcript.jsonl"} {
		want, _ := os.ReadFile(filepath.Join(root, from))
		got, err := os.ReadFile(filepath.Join(dir, to))
		if from == "settings.json" {
			// Copied with the four post options added (on) when it lacked them.
			var w, g map[string]any
			json.Unmarshal(want, &w)
			json.Unmarshal(got, &g)
			for k, v := range w {
				if !reflect.DeepEqual(g[k], v) {
					t.Errorf("settings key %s: %v, want %v", k, g[k], v)
				}
			}
			for _, k := range []string{"checkIn", "combineShares", "cancellationSync", "arAccounts"} {
				if _, ok := w[k]; !ok && g[k] != true {
					t.Errorf("settings key %s = %v, want true", k, g[k])
				}
			}
			continue
		}
		if err != nil || string(got) != string(want) {
			t.Errorf("%s -> %s: %q %v", from, to, got, err)
		}
	}
	for _, absent := range []string{"mapping/notes.txt", "runs/ai/handoff.json", "runs/20261010-163729"} {
		if _, err := os.Stat(filepath.Join(dir, absent)); err == nil {
			t.Errorf("%s copied", absent)
		}
	}
	h := a.Hotel()
	if h.Key != "HRSSG-UAT" || !h.Selected || h.Production {
		t.Errorf("selected hotel %+v", h)
	}
	if a.ExportFolder() != "in" || a.UtilityFile("ar-ledger") != "ar.csv" {
		t.Errorf("state not carried over: folder %q", a.ExportFolder())
	}
	noSentinel(t, filepath.Join(root, hotelsDir), filepath.Join(dir, ".env"), filepath.Join(dir, "tokens.csv"))
	hotels, _ := a.Hotels()
	env, _ := a.EnvStatus()
	for _, shown := range []string{mustJSON(t, hotels), mustJSON(t, env), mustJSON(t, a.Hotel())} {
		if strings.Contains(shown, sentinel) {
			t.Errorf("secret on the screen: %s", shown)
		}
	}

	// A later start reads hotels/app.json and copies nothing again.
	os.WriteFile(filepath.Join(root, ".env"), []byte("OHIP_HOTEL_ID=CHANGED\n"), 0o600)
	b, _ := hotelsApp(t, root)
	if got, _ := os.ReadFile(filepath.Join(dir, ".env")); strings.Contains(string(got), "CHANGED") {
		t.Error("the setup was copied a second time")
	}
	if b.Hotel().Key != "HRSSG-UAT" || b.ExportFolder() != "in" {
		t.Errorf("after a restart: %+v %q", b.Hotel(), b.ExportFolder())
	}
}

// TestAddHotel: a new hotel gets the mapping of the hotel picked, a .env with its Hotel ID only,
// and no secret, token file or settings; Hotel IDs are checked and never overwritten.
func TestAddHotel(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "OTHER"}); err == nil {
		t.Error("added a hotel without picking whose mapping to copy")
	}
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "../x", MappingFrom: "HRSSG-UAT"}); err == nil {
		t.Error("accepted a Hotel ID that is not a folder name")
	}
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "NOPE-UAT"}); err == nil {
		t.Error("copied the mapping of a hotel that does not exist")
	}
	c, err := a.AddHotel(AddHotelRequest{HotelID: "other", MappingFrom: "HRSSG-UAT"})
	if err != nil || c.Key != "OTHER-UAT" || c.Selected || c.Problem != "" {
		t.Fatalf("add %+v %v", c, err)
	}
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"}); err == nil {
		t.Error("added the same hotel twice")
	}
	dir := filepath.Join(root, hotelsDir, "OTHER-UAT")
	if b, _ := os.ReadFile(filepath.Join(dir, "mapping", "RoomTypes.json")); !strings.Contains(string(b), "KING") {
		t.Errorf("mapping not copied from HRSSG-UAT: %s", b)
	}
	if env, _ := os.ReadFile(filepath.Join(dir, ".env")); string(env) != "OHIP_HOTEL_ID=OTHER\n" {
		t.Errorf(".env of a new hotel: %q", env)
	}
	for _, absent := range []string{"tokens.csv", "settings.json", "store/store.db", "runs/store.db"} {
		if _, err := os.Stat(filepath.Join(dir, absent)); err == nil {
			t.Errorf("new hotel has %s", absent)
		}
	}
	noSentinel(t, dir)
	hotels, _ := a.Hotels()
	if len(hotels) != 2 || hotels[0].Key != "HRSSG-UAT" || !hotels[0].Selected || hotels[1].Key != "OTHER-UAT" {
		t.Errorf("hotels %+v", hotels)
	}
	if left, _ := filepath.Glob(filepath.Join(root, hotelsDir, ".new-*")); len(left) != 0 {
		t.Errorf("temporary folders left: %v", left)
	}
}

// TestHotelPathsSwitch: selecting a hotel moves every path with it: store, runs, mapping,
// catalogue, settings, tokens and AI sessions; each hotel keeps its own screen state.
func TestHotelPathsSwitch(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, hotelsDir, "OTHER-UAT")
	writeSnapshot(t, filepath.Join(dir, "catalogue"))
	os.WriteFile(filepath.Join(dir, "tokens.csv"), []byte("reservationId,last4,token\n"), 0o600)
	if _, err := a.SelectHotel("OTHER-UAT"); err != nil {
		t.Fatal(err)
	}
	if a.ExportFolder() != "" {
		t.Error("the screen state of HRSSG-UAT followed into OTHER-UAT")
	}
	p := a.Paths()
	want := Paths{Catalogue: filepath.Join(dir, "catalogue"), Env: filepath.Join(dir, ".env"), Mapping: filepath.Join(dir, "mapping"),
		Settings: filepath.Join(dir, "settings.json"), Store: filepath.Join(dir, "store", "store.db"), Tokens: filepath.Join(dir, "tokens.csv")}
	if p != want {
		t.Errorf("paths %+v\nwant  %+v", p, want)
	}
	if _, err := a.TestConnection(); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(f.calls[len(f.calls)-1], " ")
	for _, flag := range []string{"--env " + want.Env, "--settings " + want.Settings, "--mapping " + want.Mapping,
		"--store " + want.Store, "--tokens " + want.Tokens, "--catalogue " + want.Catalogue} {
		if !strings.Contains(args, flag) {
			t.Errorf("command lacks %q: %s", flag, args)
		}
	}
	if got := a.aiDir(); got != filepath.Join(dir, "runs", "ai") {
		t.Errorf("AI sessions in %s", got)
	}
	if env := a.toolEnv(); env.RunsDir != filepath.Join(dir, "runs") || env.MappingDir != want.Mapping || env.EnvFile != want.Env {
		t.Errorf("AI tools %+v", env)
	}
	if err := a.SetExportFolder(filepath.Join(hotelsDir, "OTHER-UAT", "export")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SelectHotel("HRSSG-UAT"); err != nil {
		t.Fatal(err)
	}
	if a.ExportFolder() != "in" || a.Paths().Catalogue != "" || !strings.Contains(a.Paths().Store, "HRSSG-UAT") {
		t.Errorf("back on HRSSG-UAT: folder %q paths %+v", a.ExportFolder(), a.Paths())
	}

	// The old screens cannot point a hotel elsewhere.
	if _, err := a.setPaths(Paths{Env: ".env", Mapping: "mapping", Store: "runs/store.db"}); err == nil {
		t.Error("SetPaths changed a hotel's paths")
	}
	if _, err := a.CopyMapping("x"); err == nil {
		t.Error("CopyMapping moved a hotel off its mapping folder")
	}
}

// TestHotelHostRules: a UAT hotel refuses a production address and a production hotel a UAT
// address, both when saved and when a hand-edited .env is used; another hotel's ID is refused.
func TestHotelHostRules(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	a.AddHotel(AddHotelRequest{HotelID: "UATH", MappingFrom: "HRSSG-UAT"})
	a.AddHotel(AddHotelRequest{HotelID: "PRDH", MappingFrom: "HRSSG-UAT", Production: true, ConfirmID: "PRDH"})

	if _, err := a.SelectHotel("UATH-UAT"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveEnv(map[string]string{"OHIP_URL": "https://prod.example.com"}); err == nil {
		t.Error("UAT hotel saved a production address")
	}
	if _, err := a.SaveEnv(map[string]string{"OHIP_HOTEL_ID": "OTHER"}); err == nil {
		t.Error("saved another hotel's ID")
	}
	if _, err := a.SaveEnv(map[string]string{"OHIP_URL": "https://x.oc-test.com"}); err != nil {
		t.Errorf("UAT address refused: %v", err)
	}
	envUAT := filepath.Join(root, hotelsDir, "UATH-UAT", ".env")
	os.WriteFile(envUAT, []byte("OHIP_HOTEL_ID=UATH\nOHIP_URL=https://prod.example.com\n"), 0o600)
	if _, err := a.TestConnection(); err == nil || !strings.Contains(err.Error(), "not a UAT address") {
		t.Errorf("UAT hotel with a production address: %v", err)
	}

	if _, err := a.SelectHotel("PRDH-PRD"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveEnv(map[string]string{"OHIP_URL": "https://x.oc-test.com"}); err == nil {
		t.Error("production hotel saved a UAT address")
	}
	if _, err := a.SaveEnv(map[string]string{"OHIP_URL": "https://prod.example.com"}); err != nil {
		t.Errorf("production address refused: %v", err)
	}
	if _, err := a.TestConnection(); err != nil {
		t.Errorf("production hotel with its lock and address refused: %v", err)
	}
	envPRD := filepath.Join(root, hotelsDir, "PRDH-PRD", ".env")
	b, _ := os.ReadFile(envPRD)
	os.WriteFile(envPRD, []byte(strings.Replace(string(b), "prod.example.com", "x.oc-test.com", 1)), 0o600)
	if _, err := a.TestConnection(); err == nil || !strings.Contains(err.Error(), "UAT address") {
		t.Errorf("production hotel with a UAT address: %v", err)
	}
}

// TestAllowProductionOnlyFromCheckbox: only Add hotel with Production ticked and the Hotel ID
// typed again writes the lock; a UAT hotel never has it; SaveEnv cannot write it; a production
// hotel without it, or a UAT hotel with it, is refused; the screen never names it.
func TestAllowProductionOnlyFromCheckbox(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	for _, confirm := range []string{"", "PRDX"} {
		if _, err := a.AddHotel(AddHotelRequest{HotelID: "PRDH", MappingFrom: "HRSSG-UAT", Production: true, ConfirmID: confirm}); err == nil {
			t.Errorf("production hotel added with confirm %q", confirm)
		}
	}
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "PRDH", MappingFrom: "HRSSG-UAT", Production: true, ConfirmID: "prdh"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "UATH", MappingFrom: "HRSSG-UAT"}); err != nil {
		t.Fatal(err)
	}
	envPRD := filepath.Join(root, hotelsDir, "PRDH-PRD", ".env")
	envUAT := filepath.Join(root, hotelsDir, "UATH-UAT", ".env")
	if b, _ := os.ReadFile(envPRD); !strings.Contains(string(b), "ALLOW_PRODUCTION=true") {
		t.Errorf("production hotel .env %q", b)
	}
	if b, _ := os.ReadFile(envUAT); strings.Contains(string(b), "ALLOW_PRODUCTION") {
		t.Errorf("UAT hotel .env %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, hotelsDir, "PRDH-UAT")); err == nil {
		t.Error("the production box made a UAT folder")
	}

	if _, err := a.SelectHotel("UATH-UAT"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveEnv(map[string]string{"ALLOW_PRODUCTION": "true"}); err == nil {
		t.Error("SaveEnv wrote the production lock")
	}
	os.WriteFile(envUAT, []byte("OHIP_HOTEL_ID=UATH\nALLOW_PRODUCTION=true\n"), 0o600)
	n := len(f.calls)
	if _, err := a.TestConnection(); err == nil || len(f.calls) != n {
		t.Errorf("UAT hotel with the lock ran a command: %v", err)
	}

	if _, err := a.SelectHotel("PRDH-PRD"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(envPRD, []byte("OHIP_HOTEL_ID=PRDH\nOHIP_URL=https://prod.example.com\n"), 0o600)
	if _, err := a.TestConnection(); err == nil || len(f.calls) != n {
		t.Errorf("production hotel without the lock ran a command: %v", err)
	}
	env, _ := a.EnvStatus()
	hotels, _ := a.Hotels()
	for _, shown := range []string{mustJSON(t, env.Problems), mustJSON(t, hotels)} {
		if strings.Contains(shown, "ALLOW_PRODUCTION") {
			t.Errorf("the lock is named on the screen: %s", shown)
		}
	}
	if len(env.Problems) == 0 {
		t.Error("the production hotel without its lock shows no problem")
	}
}

// TestSelectHotelWhileBusy: no switch while a command or an AI answer runs, or while the
// assistant's own window is open.
func TestSelectHotelWhileBusy(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"})
	a.mu.Lock()
	a.busy = true
	a.mu.Unlock()
	if _, err := a.SelectHotel("OTHER-UAT"); err == nil {
		t.Error("switched while a command runs")
	}
	a.mu.Lock()
	a.busy = false
	a.mu.Unlock()
	a.ai.mu.Lock()
	a.ai.busy = true
	a.ai.mu.Unlock()
	if _, err := a.SelectHotel("OTHER-UAT"); err == nil {
		t.Error("switched while the AI answers")
	}
	a.ai.mu.Lock()
	a.ai.busy = false
	a.ai.mu.Unlock()
	a.ai.running = func(id string) bool { return id == AssistantLockID }
	if _, err := a.SelectHotel("OTHER-UAT"); err == nil {
		t.Error("switched while the assistant's window is open")
	}
	a.ai.running = func(string) bool { return false }
	if a.Hotel().Key != "HRSSG-UAT" {
		t.Errorf("a refused switch changed the hotel to %s", a.Hotel().Key)
	}
	if _, err := a.SelectHotel("OTHER-UAT"); err != nil {
		t.Errorf("free switch refused: %v", err)
	}
	if _, err := a.SelectHotel("../HRSSG-UAT"); err == nil {
		t.Error("selected a path outside hotels/")
	}
}

// TestGatePerHotel: the Post gate of one hotel never opens another's, also for the same export
// folder and for a result that arrives after a switch; it survives a restart.
func TestGatePerHotel(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	replaceStore(t, filepath.Join(root, hotelsDir, "HRSSG-UAT", "store", "store.db")) // the fixture's placeholder is no store
	a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"})
	in := hotelIn(t, root, "HRSSG-UAT")
	other := hotelIn(t, root, "OTHER-UAT")
	a.Validate(in, false, false, false)
	a.DryRun(in, PostChoice{})
	if g := a.PostGate(in); g.Reason != "" {
		t.Fatalf("HRSSG-UAT gate %+v", g)
	}
	gen := a.switchCount()
	if _, err := a.SelectHotel("OTHER-UAT"); err != nil {
		t.Fatal(err)
	}
	if g := a.PostGate(in); g.Validated || g.DryRun {
		t.Errorf("OTHER-UAT gate opened by HRSSG-UAT: %+v", g)
	}
	if g := a.PostGate(other); g.Validated || g.DryRun {
		t.Errorf("OTHER-UAT's own folder open without a check: %+v", g)
	}
	// A validate of HRSSG-UAT that finishes after the switch is dropped.
	a.mark(gen, func() map[string]string { return a.validated }, other, true)
	if g := a.PostGate(other); g.Validated {
		t.Error("a result from before the switch opened OTHER-UAT's gate")
	}
	if _, err := a.SelectHotel("HRSSG-UAT"); err != nil {
		t.Fatal(err)
	}
	if g := a.PostGate(in); g.Reason != "" {
		t.Errorf("HRSSG-UAT gate lost by the switch: %+v", g)
	}
	b, _ := hotelsApp(t, root) // restart
	if g := b.PostGate(in); g.Reason != "" {
		t.Errorf("gate lost by a restart: %+v", g)
	}
}

// TestNoHotelSelected: with workspaces on and no hotel selected, commands and the .env are
// refused rather than falling back to the working folder's files.
func TestNoHotelSelected(t *testing.T) {
	root := legacySetup(t)
	hotelsApp(t, root)
	os.WriteFile(filepath.Join(root, hotelsDir, appStateFile), []byte(`{"hotel":""}`), 0o644)
	a, f := hotelsApp(t, root)
	if a.Hotel().Key != "" {
		t.Fatalf("hotel %+v", a.Hotel())
	}
	if _, err := a.TestConnection(); err == nil || len(f.calls) != 0 {
		t.Errorf("command ran without a hotel: %v", err)
	}
	if _, err := a.EnvStatus(); err == nil {
		t.Error("EnvStatus read a .env without a hotel")
	}
	if _, err := a.SaveEnv(map[string]string{"OHIP_URL": "https://x.oc-test.com"}); err == nil {
		t.Error("SaveEnv wrote without a hotel")
	}
}

// TestCheckHotelEnv covers the rules on their own.
func TestCheckHotelEnv(t *testing.T) {
	uat, prd := Hotel{HotelID: "H"}, Hotel{HotelID: "H", Production: true}
	for _, c := range []struct {
		name string
		h    Hotel
		env  config.EnvStatus
		ok   bool
	}{
		{"uat empty", uat, config.EnvStatus{}, true},
		{"uat host", uat, config.EnvStatus{Host: "a.oc-test.com"}, true},
		{"uat look-alike", uat, config.EnvStatus{Host: "evil-oc-test.com"}, false},
		{"uat prod host", uat, config.EnvStatus{Host: "prod.example.com"}, false},
		{"uat lock", uat, config.EnvStatus{AllowProduction: true}, false},
		{"other hotel", uat, config.EnvStatus{HotelID: "X"}, false},
		{"prd ok", prd, config.EnvStatus{Host: "prod.example.com", AllowProduction: true}, true},
		{"prd no lock", prd, config.EnvStatus{Host: "prod.example.com"}, false},
		{"prd uat host", prd, config.EnvStatus{Host: "a.oc-test.com", AllowProduction: true}, false},
	} {
		if err := checkHotelEnv(c.h, c.env); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		} else if err != nil && strings.Contains(err.Error(), "ALLOW_PRODUCTION") {
			t.Errorf("%s names the lock: %v", c.name, err)
		}
	}
}
