package ui

import (
	"crypto/ed25519"
	"crypto/rand"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/license"
	"oxi2ohip/internal/mapping"
)

// Throwaway keys and machine codes only (phase 30c): never the real licence key.
const (
	testMachine  = "AAAA-BBBB-CCCC-DDDD"
	otherMachine = "ZZZZ-ZZZZ-ZZZZ-ZZZZ"
)

// licenceFixture switches the app's gate to a throwaway key at a fixed date (2026-11-20) and
// returns a code maker; the open gate of TestMain is put back afterwards.
func licenceFixture(t *testing.T) func(l license.Licence) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	g := license.Gate{
		PublicKey: pub,
		SeenPath:  filepath.Join(t.TempDir(), "seen.json"),
		Now:       func() time.Time { return time.Date(2026, 11, 20, 10, 0, 0, 0, time.Local) },
		Machine:   func() (string, error) { return testMachine, nil },
	}
	oldGate, oldInstall, oldMachine := cli.LicenceGate, licenceInstall, machineCode
	cli.LicenceGate, licenceInstall = g.Open, g.Install
	machineCode = g.Machine
	t.Cleanup(func() { cli.LicenceGate, licenceInstall, machineCode = oldGate, oldInstall, oldMachine })
	return func(l license.Licence) string {
		l.V, l.Issued = 1, "2026-11-01"
		l.Customer = "Test"
		if l.ID == "" {
			l.ID = "L-TEST"
		}
		if l.Machine == "" {
			l.Machine = testMachine
		}
		code, err := license.Encode(l, priv)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
}

// licensedApp is a test app whose .env names hotel HRSSG.
func licensedApp(t *testing.T) (*App, *fakeCLI, string) {
	t.Helper()
	a, f, root := testApp(t)
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("OHIP_HOTEL_ID=HRSSG\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return a, f, root
}

// TestLicenceState: the Connect screen's licence block for each case; the code is never in it.
func TestLicenceState(t *testing.T) {
	code := licenceFixture(t)
	valid := license.Licence{Hotel: "HRSSG", From: "2026-11-01", To: "2026-12-31"}
	cases := []struct {
		name   string
		code   string // "" = no licence file
		open   bool
		reason string
		warn   string
	}{
		{"no licence", "", false, "no licence for this hotel", ""},
		{"valid", code(valid), true, "", ""},
		{"three days left", code(license.Licence{Hotel: "HRSSG", From: "2026-11-01", To: "2026-11-23"}), true, "", "ends in 3 days"},
		{"ended", code(license.Licence{Hotel: "HRSSG", From: "2026-10-01", To: "2026-11-19"}), false, "ended on 2026-11-19", ""},
		{"other hotel", code(license.Licence{Hotel: "PDXSIN", From: "2026-11-01", To: "2026-12-31"}), false, "for hotel PDXSIN, not HRSSG", ""},
		{"other machine", code(license.Licence{Hotel: "HRSSG", Machine: otherMachine, From: "2026-11-01", To: "2026-12-31"}), false, "another machine", ""},
		{"not started", code(license.Licence{Hotel: "HRSSG", From: "2026-12-01", To: "2026-12-31"}), false, "starts on 2026-12-01", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, _, root := licensedApp(t)
			if c.code != "" {
				os.WriteFile(filepath.Join(root, license.FileName), []byte(c.code+"\n"), 0o600)
			}
			st := a.Licence()
			if st.Machine != testMachine {
				t.Errorf("machine %q", st.Machine)
			}
			if st.Open != c.open || !strings.Contains(st.Reason, c.reason) || (c.reason == "" && st.Reason != "") {
				t.Errorf("open %v reason %q, want %v %q", st.Open, st.Reason, c.open, c.reason)
			}
			if !strings.Contains(st.Warning, c.warn) || (c.warn == "" && st.Warning != "") {
				t.Errorf("warning %q, want %q", st.Warning, c.warn)
			}
			if c.code != "" && (st.Status == nil || st.Status.ID != "L-TEST") {
				t.Errorf("status %+v: a licence that decodes keeps its status", st.Status)
			}
			if c.code != "" && strings.Contains(strings.Join(fieldsOf(st), "|"), c.code) {
				t.Error("the licence code is in the state")
			}
			if err := a.licensed(); (err == nil) != c.open {
				t.Errorf("licensed() = %v with open %v", err, c.open)
			}
		})
	}
}

// fieldsOf flattens the state's text for the "never the code" check.
func fieldsOf(st LicenceState) []string {
	out := []string{st.Machine, st.Reason, st.Warning}
	if st.Status != nil {
		v := reflect.ValueOf(*st.Status)
		for i := 0; i < v.NumField(); i++ {
			out = append(out, reflect.ValueOf(v.Field(i).Interface()).String())
		}
	}
	return out
}

// TestInstallLicence: a good code is saved in the hotel folder and opens the app; a bad one is
// refused and writes nothing; the state never carries the code.
func TestInstallLicence(t *testing.T) {
	code := licenceFixture(t)
	a, _, root := licensedApp(t)
	file := filepath.Join(root, license.FileName)

	for _, bad := range []string{"", "V5OC1-garbage", code(license.Licence{Hotel: "PDXSIN", From: "2026-11-01", To: "2026-12-31"})} {
		st, err := a.InstallLicence(bad)
		if err == nil || st.Open {
			t.Errorf("bad code installed: %v %+v", err, st)
		}
		if _, err := os.Stat(file); err == nil {
			t.Fatalf("a refused code was written")
		}
	}
	good := code(license.Licence{Hotel: "HRSSG", From: "2026-11-01", To: "2026-12-31"})
	st, err := a.InstallLicence("  " + good + "\n")
	if err != nil || !st.Open || st.Status == nil || st.Status.To != "2026-12-31" {
		t.Fatalf("install: %v %+v", err, st)
	}
	if raw, _ := os.ReadFile(file); strings.TrimSpace(string(raw)) != good {
		t.Error("the licence file does not hold the code")
	}
	if strings.Contains(strings.Join(fieldsOf(st), "|"), good) {
		t.Error("the licence code is in the state")
	}
	// Replace: a later licence overwrites the file.
	later := code(license.Licence{ID: "L-TEST-2", Hotel: "HRSSG", From: "2026-11-01", To: "2027-03-31"})
	if st, err := a.InstallLicence(later); err != nil || st.Status.ID != "L-TEST-2" {
		t.Errorf("replace: %v %+v", err, st)
	}
}

// TestLockedMethodsRefuse: without a licence, functions that run no CLI command refuse with
// the reason and change no file.
func TestLockedMethodsRefuse(t *testing.T) {
	licenceFixture(t)
	a, f, root := licensedApp(t)
	before := tree(t, root)
	calls := []struct {
		name string
		call func() error
	}{
		{"SaveMapping", func() error { _, err := a.SaveMapping("RoomTypes", mapping.Doc{}); return err }},
		{"MoveFiles", func() error { _, err := a.MoveFiles("in", []string{"a.xml"}, "FAILED"); return err }},
		{"AIAsk", func() error { return a.AIAsk("hello") }},
		{"SetPostingSettings", func() error { _, err := a.SetPostingSettings(PostingSettings{}); return err }},
		{"CreateMappingTemplate", func() error {
			_, err := a.CreateMappingTemplate(filepath.Join(root, "t.xlsx"), nil, "in", false)
			return err
		}},
		{"SetExportFolder", func() error { return a.SetExportFolder("in") }},
		{"Validate", func() error { _, err := a.Validate("in", true, false, false); return err }},
	}
	for _, c := range calls {
		if err := c.call(); err == nil || !strings.Contains(err.Error(), "no licence for this hotel") {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if len(f.calls) > 0 {
		t.Errorf("commands ran: %v", f.calls)
	}
	after := tree(t, root)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("files changed:\n%v\n%v", before, after)
	}
}

// licenceFree are the bound functions that work without a licence: the licence block itself,
// picking or adding a hotel and its credentials (OHIP_HOTEL_ID must match the licence), the
// window mode and the error log.
var licenceFree = map[string]bool{
	"Licence": true, "InstallLicence": true, "Hotels": true, "Hotel": true, "SelectHotel": true, "AddHotel": true,
	"EnvStatus": true, "SaveEnv": true, "Browse": true, "Mode": true, "LogClientError": true,
}

// noErrorGetters are the bound functions with no error result. Each only reads the app's
// remembered state or stops a task, so it stays open without a licence; a new one must be
// added here on purpose (or return an error and check the licence).
var noErrorGetters = map[string]bool{
	"AINew": true, "AIStop": true, "AIStartOpen": true, "ExportFolder": true, "Subfolders": true, "Paths": true,
	"ForgetExportCodes": true, "MappingShared": true, "PostGate": true, "Cancel": true, "EndCheck": true, "AvailabilityInputs": true,
	"ListsAge": true, "MapCheckState": true, "PausePost": true, "ResumePost": true, "StopPost": true, "CloseAfterPost": true, "PostFinished": true, "PostState": true,
	"TrackingFiles": true, "InHouseFile": true, "FileTimes": true, "UpdateActions": true, "UtilityPostReady": true, "UtilityReport": true,
	"UtilityFile": true, "UtilityWaiting": true, "UtilityOverview": true, "StoreProblem": true, "RunningTask": true,
}

// TestEveryMethodGated: every exported *App method that returns an error starts with the
// licence check, unless it is in licenceFree; every one without an error result is a listed
// getter. Wails v2 has no hook before a bound call, so the rule is kept by reading the source.
func TestEveryMethodGated(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var bad []string
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || !fd.Name.IsExported() || !isApp(fd.Recv.List[0].Type) {
				continue
			}
			name := fd.Name.Name
			seen[name] = true
			switch {
			case !returnsError(fd):
				if !noErrorGetters[name] && !licenceFree[name] {
					bad = append(bad, name+": no error result and not a listed getter")
				}
			case licenceFree[name]:
			case !startsWithLicensed(fd):
				bad = append(bad, name+": does not start with a.licensed()")
			}
		}
	}
	for name := range noErrorGetters {
		if !seen[name] {
			bad = append(bad, name+": listed getter no longer exists")
		}
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Error(b)
	}
}

func isApp(e ast.Expr) bool {
	st, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := st.X.(*ast.Ident)
	return ok && id.Name == "App"
}

func returnsError(fd *ast.FuncDecl) bool {
	if fd.Type.Results == nil {
		return false
	}
	for _, r := range fd.Type.Results.List {
		if id, ok := r.Type.(*ast.Ident); ok && id.Name == "error" {
			return true
		}
	}
	return false
}

// startsWithLicensed: the first statement is `if err := a.licensed(); err != nil { return ... }`.
func startsWithLicensed(fd *ast.FuncDecl) bool {
	if fd.Body == nil || len(fd.Body.List) == 0 {
		return false
	}
	is, ok := fd.Body.List[0].(*ast.IfStmt)
	if !ok || is.Init == nil {
		return false
	}
	as, ok := is.Init.(*ast.AssignStmt)
	if !ok || len(as.Rhs) != 1 {
		return false
	}
	call, ok := as.Rhs[0].(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "licensed"
}
