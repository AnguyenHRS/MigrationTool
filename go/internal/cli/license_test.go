package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/license"
)

// TestMain opens the gate for the CLI tests, which run commands without a licence file. The
// licence tests below put their own gate back.
func TestMain(m *testing.M) {
	LicenceGate = func(string) (license.Status, func(), error) { return license.Status{}, func() {}, nil }
	os.Exit(withStateDir(m))
}

// gateLog swaps in a gate that records the .env files it is asked about and refuses ones
// named in refuse.
func gateLog(t *testing.T, refuse map[string]bool, st license.Status) *[]string {
	t.Helper()
	old := LicenceGate
	t.Cleanup(func() { LicenceGate = old })
	var asked []string
	LicenceGate = func(env string) (license.Status, func(), error) {
		asked = append(asked, filepath.Base(filepath.Dir(env)))
		if refuse[filepath.Base(filepath.Dir(env))] {
			return st, nil, &license.CheckError{Reason: "the licence for hotel X ended on 2027-02-28"}
		}
		return st, func() {}, nil
	}
	return &asked
}

func envIn(t *testing.T, root, hotel string) string {
	t.Helper()
	dir := filepath.Join(root, hotel)
	os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, ".env")
	os.WriteFile(p, []byte("OHIP_HOTEL_ID="+hotel+"\n"), 0o600)
	return p
}

func TestLicenceGateRefuses(t *testing.T) {
	root := t.TempDir()
	a, b := envIn(t, root, "A"), envIn(t, root, "B")
	tests := []struct {
		name    string
		args    []string
		refuse  map[string]bool
		want    int
		wantErr string
		asked   string
	}{
		{"licensed", []string{"--env", a, "transform"}, nil, exitError, "", "A"}, // transform's own usage error
		{"refused", []string{"--env", a, "transform"}, map[string]bool{"A": true}, exitError, "licence: the licence for hotel X ended", "A"},
		{"env after the command", []string{"--env", a, "validate", "--env", b, "x"}, map[string]bool{"B": true}, exitError, "licence (", "A,B"},
		{"env after a positional", []string{"--env", a, "validate", "x", "--env", b}, map[string]bool{"B": true}, exitError, "licence (", "A,B"},
		{"env=value form", []string{"--env", a, "validate", "-env=" + b}, map[string]bool{"B": true}, exitError, "licence (", "A,B"},
		{"same env twice", []string{"--env", a, "validate", "--env", a}, map[string]bool{"A": true}, exitError, "licence:", "A"},
		{"version is free", []string{"--env", a, "version"}, map[string]bool{"A": true}, exitOK, "", ""},
		{"license is free", []string{"--env", a, "license"}, map[string]bool{"A": true}, exitError, "usage: oxi2ohip license", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asked := gateLog(t, tt.refuse, license.Status{})
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), tt.args, &stdout, &stderr)
			if code != tt.want {
				t.Errorf("exit %d, want %d (stderr %s)", code, tt.want, stderr.String())
			}
			if tt.wantErr != "" && !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr %q, want %q", stderr.String(), tt.wantErr)
			}
			if got := strings.Join(*asked, ","); got != tt.asked {
				t.Errorf("asked %q, want %q", got, tt.asked)
			}
		})
	}
}

func TestLicenceEnvsLeavesOutMissing(t *testing.T) {
	root := t.TempDir()
	a := envIn(t, root, "A")
	missing := filepath.Join(root, "none", ".env")
	if got := licenceEnvs([]string{"--env", missing}, a, true); len(got) != 1 || got[0] != a {
		t.Errorf("got %v", got)
	}
	if got := licenceEnvs(nil, missing, false); len(got) != 1 || got[0] != missing {
		t.Errorf("none exists: got %v", got)
	}
}

// TestLicenceEnvsDefaultTop: the default .env (not given) is left out only when the command's
// first argument is an --env, which the command parses before anything else.
func TestLicenceEnvsDefaultTop(t *testing.T) {
	root := t.TempDir()
	top, b := envIn(t, root, "TOP"), envIn(t, root, "B")
	tests := []struct {
		name   string
		args   []string
		topSet bool
		want   []string
	}{
		{"default top, --env first", []string{"--env", b, "--xml-access"}, false, []string{b}},
		{"default top, -env=value first", []string{"-env=" + b}, false, []string{b}},
		{"explicit top, --env first", []string{"--env", b}, true, []string{top, b}},
		{"default top, --env after a flag", []string{"--run", "x", "--env", b}, false, []string{top, b}},
		{"default top, --env after a positional", []string{"x", "--env", b}, false, []string{top, b}},
		{"default top, --env without value", []string{"--env"}, false, []string{top}},
		{"default top, no --env", []string{"x"}, false, []string{top}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := licenceEnvs(tt.args, top, tt.topSet); strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// TestMCPSkipsDefaultEnv: the app starts the tool server as `mcp --env <hotel .env> ...` from
// the tool's folder; that folder's own .env has no licence and must not stop the server.
func TestMCPSkipsDefaultEnv(t *testing.T) {
	root := t.TempDir()
	hotel := envIn(t, root, "H")
	os.WriteFile(filepath.Join(root, ".env"), []byte("OHIP_HOTEL_ID=OTHER\n"), 0o600)
	wd, _ := os.Getwd()
	os.Chdir(root)
	t.Cleanup(func() { os.Chdir(wd) })
	asked := gateLog(t, map[string]bool{filepath.Base(root): true}, license.Status{})
	var stdout, stderr bytes.Buffer
	run(context.Background(), []string{"mcp", "--env", hotel, "--bogus-flag"}, &stdout, &stderr)
	if strings.Contains(stderr.String(), "licence") {
		t.Errorf("refused by the folder's .env: %s", stderr.String())
	}
	if got := strings.Join(*asked, ","); got != "H" {
		t.Errorf("asked %q, want H", got)
	}
}

func TestLicenceWarning(t *testing.T) {
	root := t.TempDir()
	a := envIn(t, root, "A")
	gateLog(t, nil, license.Status{To: "2027-02-28", DaysLeft: 2, Warn: true})
	var stdout, stderr bytes.Buffer
	run(context.Background(), []string{"--env", a, "transform"}, &stdout, &stderr)
	if !strings.Contains(stderr.String(), "warning: the licence ends in 2 days, on 2027-02-28") {
		t.Errorf("stderr %q", stderr.String())
	}
}

func TestLicenseCommand(t *testing.T) {
	root := t.TempDir()
	a := envIn(t, root, "A")
	gateLog(t, nil, license.Status{Hotel: "A", To: "2027-02-28", DaysLeft: 40})
	oldInstall := licenceInstall
	t.Cleanup(func() { licenceInstall = oldInstall })
	var gotCode string
	licenceInstall = func(env, code string) (license.Status, error) {
		gotCode = code
		if code == "bad" {
			return license.Status{}, errors.New("the licence code is not valid")
		}
		return license.Status{Hotel: "A", To: "2027-02-28", DaysLeft: 40}, nil
	}

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--env", a, "license", "install", "  V5OC1-secretcode  "}, &stdout, &stderr); code != exitOK {
		t.Fatalf("install exit %d: %s", code, stderr.String())
	}
	if gotCode != "V5OC1-secretcode" {
		t.Errorf("installed %q", gotCode)
	}
	if strings.Contains(stdout.String()+stderr.String(), "secretcode") {
		t.Error("the code was printed")
	}
	if !strings.Contains(stdout.String(), `"daysLeft": 40`) {
		t.Errorf("stdout %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--env", a, "license", "install", "bad"}, &stdout, &stderr); code != exitError {
		t.Errorf("bad code exit %d", code)
	}
	if !strings.Contains(stderr.String(), "not valid") {
		t.Errorf("stderr %q", stderr.String())
	}

	stdout.Reset()
	if code := run(context.Background(), []string{"--env", a, "license", "status"}, &stdout, &stderr); code != exitOK {
		t.Errorf("status exit %d", code)
	}
	if !strings.Contains(stdout.String(), `"hotel": "A"`) {
		t.Errorf("status %s", stdout.String())
	}
}
