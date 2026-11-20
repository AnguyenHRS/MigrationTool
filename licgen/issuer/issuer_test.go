package issuer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/license"
)

const machine = "ABCD-EFGH-IJKL-MNOP"

func newDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "keys")
	if _, err := Keygen(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func req() Request {
	return Request{Customer: " Test Hotel ", Hotel: " hrssg ", Machine: "abcd-efgh-ijkl-mnop", From: "2026-12-01", To: "2027-02-28"}
}

func TestKeygenNeverReplaces(t *testing.T) {
	dir := newDir(t)
	before, _ := os.ReadFile(filepath.Join(dir, PrivateFile))
	if _, err := Keygen(dir); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second keygen: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, PrivateFile))
	if string(before) != string(after) {
		t.Error("the private key changed")
	}
}

func TestIssueAcceptedByTheTool(t *testing.T) {
	dir := newDir(t)
	out, err := Issue(dir, req(), time.Date(2026, 11, 20, 10, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	if out.ID != "L-20261120-001" || out.Hotel != "HRSSG" || out.Machine != machine || out.Customer != "Test Hotel" {
		t.Errorf("issued %+v", out)
	}

	// The tool's own gate, with this folder's public key, opens on it.
	pub, _ := PublicKey(dir)
	hotel := t.TempDir()
	env := filepath.Join(hotel, ".env")
	os.WriteFile(env, []byte("OHIP_HOTEL_ID=HRSSG\n"), 0o600)
	now := time.Date(2027, 1, 10, 9, 0, 0, 0, time.Local)
	g := license.Gate{PublicKey: pub, Now: func() time.Time { return now },
		Machine: func() (string, error) { return machine, nil }}
	st, err := g.Install(env, out.Code)
	if err != nil {
		t.Fatal(err)
	}
	if st.ID != out.ID || st.DaysLeft != 49 {
		t.Errorf("status %+v", st)
	}

	// A code with one letter changed is refused.
	changed := []byte(out.Code)
	i := len(license.Prefix) + 5
	if changed[i] == 'x' {
		changed[i] = 'y'
	} else {
		changed[i] = 'x'
	}
	if _, err := Verify(dir, string(changed)); err == nil {
		t.Error("a changed code verified")
	}
}

func TestIssueNumbersAndLog(t *testing.T) {
	dir := newDir(t)
	day1 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.Local)
	ids := []string{}
	for _, now := range []time.Time{day1, day1, day1.AddDate(0, 0, 1)} {
		out, err := Issue(dir, req(), now)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, out.ID)
	}
	if strings.Join(ids, ",") != "L-20261120-001,L-20261120-002,L-20261121-001" {
		t.Errorf("ids %v", ids)
	}
	rows, err := List(dir)
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows %d, %v", len(rows), err)
	}
	l, err := Verify(dir, rows[1].Code)
	if err != nil || l.ID != "L-20261120-002" {
		t.Errorf("logged code: %+v %v", l, err)
	}
}

func TestIssueRefuses(t *testing.T) {
	dir := newDir(t)
	now := time.Now()
	bad := []Request{
		{Hotel: "", Machine: machine, From: "2026-12-01", To: "2027-01-01"},
		{Hotel: "H", Machine: "ABC", From: "2026-12-01", To: "2027-01-01"},
		{Hotel: "H", Machine: machine, From: "2026-12-01", To: "2026-11-01"},
		{Hotel: "H", Machine: machine, From: "", To: "2027-01-01"},
	}
	for i, r := range bad {
		if _, err := Issue(dir, r, now); err == nil {
			t.Errorf("case %d issued", i)
		}
	}
	if rows, _ := List(dir); len(rows) != 0 {
		t.Errorf("refused requests were logged: %d", len(rows))
	}
}

func TestMismatchedKeyPair(t *testing.T) {
	dir, other := newDir(t), newDir(t)
	pub, _ := os.ReadFile(filepath.Join(other, PublicFile))
	os.WriteFile(filepath.Join(dir, PublicFile), pub, 0o644)
	if _, err := Issue(dir, req(), time.Now()); err == nil || !strings.Contains(err.Error(), "not one key pair") {
		t.Errorf("err = %v", err)
	}
}

func TestNoKey(t *testing.T) {
	dir := t.TempDir()
	if _, err := Issue(dir, req(), time.Now()); err == nil || !strings.Contains(err.Error(), "licgen keygen") {
		t.Errorf("err = %v", err)
	}
}
