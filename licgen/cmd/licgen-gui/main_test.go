package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/licgen/issuer"
)

// The CLI and the window make the same code for the same input: each gets a copy of one key
// folder, issues the first licence of the day, and the codes are equal.
func TestCLIAndGUIGiveTheSameCode(t *testing.T) {
	keys := filepath.Join(t.TempDir(), "keys")
	if _, err := issuer.Keygen(keys); err != nil {
		t.Fatal(err)
	}
	copyDir := func() string {
		d := filepath.Join(t.TempDir(), "keys")
		os.MkdirAll(d, 0o700)
		for _, f := range []string{issuer.PrivateFile, issuer.PublicFile} {
			b, _ := os.ReadFile(filepath.Join(keys, f))
			os.WriteFile(filepath.Join(d, f), b, 0o600)
		}
		return d
	}
	cliDir, guiDir := copyDir(), copyDir()
	r := issuer.Request{Customer: "Test", Hotel: "HRSSG", Machine: "ABCD-EFGH-IJKL-MNOP", From: "2026-12-01", To: "2027-02-28"}

	cmd := exec.Command("go", "run", "../licgen", "issue", "--dir", cliDir, "--customer", r.Customer,
		"--hotel", r.Hotel, "--machine", r.Machine, "--from", r.From, "--to", r.To)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("licgen issue: %v\n%s", err, errb.String())
	}
	got, err := (&App{dir: guiDir}).Issue(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != got.Code {
		t.Errorf("CLI %q\nGUI %q", strings.TrimSpace(out.String()), got.Code)
	}
}
