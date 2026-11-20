package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testMachine = "ABCD-EFGH-IJKL-MNOP"

// testKey makes a throwaway key pair; no real key is ever used in tests.
func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func testLicence() Licence {
	return Licence{V: 1, ID: "L-0001", Customer: "Test Hotel", Hotel: "HRSSG", Machine: testMachine,
		From: "2026-12-01", To: "2027-02-28", Issued: "2026-11-20"}
}

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func TestEncodeDecode(t *testing.T) {
	pub, priv := testKey(t)
	code, err := Encode(testLicence(), priv)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code, Prefix) {
		t.Fatalf("code %q has no prefix", code)
	}
	// A pasted code may be wrapped over lines.
	wrapped := code[:20] + "\n  " + code[20:] + "\n"
	got, err := Decode(wrapped, pub)
	if err != nil {
		t.Fatal(err)
	}
	if got != testLicence() {
		t.Errorf("got %+v", got)
	}
}

func TestDecodeRefuses(t *testing.T) {
	pub, priv := testKey(t)
	otherPub, _ := testKey(t)
	code, _ := Encode(testLicence(), priv)
	// Changing one letter of the payload breaks the signature.
	i := len(Prefix) + 10
	flipped := []byte(code)
	if flipped[i] == 'A' {
		flipped[i] = 'B'
	} else {
		flipped[i] = 'A'
	}
	tests := []struct {
		name string
		code string
		pub  ed25519.PublicKey
		want error
	}{
		{"tampered", string(flipped), pub, nil}, // ErrSignature or ErrFormat
		{"other key", code, otherPub, ErrSignature},
		{"no key built in", code, nil, ErrNoKey},
		{"no prefix", strings.TrimPrefix(code, Prefix), pub, ErrFormat},
		{"no signature", strings.Split(code, ".")[0], pub, ErrFormat},
		{"empty", "", pub, ErrFormat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(tt.code, tt.pub)
			if err == nil {
				t.Fatal("accepted")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestEncodeValidates(t *testing.T) {
	_, priv := testKey(t)
	bad := []func(*Licence){
		func(l *Licence) { l.Hotel = " " },
		func(l *Licence) { l.Machine = "abc" },
		func(l *Licence) { l.To = "2026-11-30" },
		func(l *Licence) { l.From = "1 Dec" },
		func(l *Licence) { l.ID = "" },
		func(l *Licence) { l.V = 2 },
	}
	for i, change := range bad {
		l := testLicence()
		change(&l)
		if _, err := Encode(l, priv); err == nil {
			t.Errorf("case %d: encoded %+v", i, l)
		}
	}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name     string
		hotel    string
		machine  string
		now      string
		seen     string
		wantErr  string
		wantDays int
		wantWarn bool
	}{
		{"first day", "HRSSG", testMachine, "2026-12-01 08:00", "", "", 89, false},
		{"hotel lower case", "hrssg", testMachine, "2027-01-10 08:00", "", "", 49, false},
		{"4 days left", "HRSSG", testMachine, "2027-02-24 08:00", "", "", 4, false},
		{"3 days left warns", "HRSSG", testMachine, "2027-02-25 08:00", "", "", 3, true},
		{"last day", "HRSSG", testMachine, "2027-02-28 23:59", "", "", 0, true},
		{"after end", "HRSSG", testMachine, "2027-03-01 00:00", "", "ended on 2027-02-28", 0, false},
		{"before start", "HRSSG", testMachine, "2026-11-30 23:59", "", "starts on 2026-12-01", 0, false},
		{"other hotel", "PDXSIN", testMachine, "2027-01-10 08:00", "", "for hotel HRSSG, not PDXSIN", 0, false},
		{"no hotel", "", testMachine, "2027-01-10 08:00", "", "no OHIP_HOTEL_ID", 0, false},
		{"other machine", "HRSSG", "ZZZZ-EFGH-IJKL-MNOP", "2027-01-10 08:00", "", "another machine", 0, false},
		{"clock turned back", "HRSSG", testMachine, "2027-01-10 08:00", "2027-02-10 08:00", "behind the last date", 0, false},
		{"seen after the end", "HRSSG", testMachine, "2027-02-27 08:00", "2027-03-05 08:00", "ended on 2027-02-28", 0, false},
		{"seen the day after (UTC)", "HRSSG", testMachine, "2027-02-28 08:00", "2027-03-01 02:00", "", 0, true},
		{"clock a little behind", "HRSSG", testMachine, "2027-01-10 08:00", "2027-01-11 08:00", "", 49, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen time.Time
			if tt.seen != "" {
				seen = at(tt.seen)
			}
			st, err := Check(testLicence(), tt.hotel, tt.machine, at(tt.now), seen)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if st.DaysLeft != tt.wantDays || st.Warn != tt.wantWarn {
				t.Errorf("days %d warn %v, want %d %v", st.DaysLeft, st.Warn, tt.wantDays, tt.wantWarn)
			}
		})
	}
}

func TestWarning(t *testing.T) {
	for days, want := range map[int]string{
		0: "ends today (2027-02-28)", 1: "ends tomorrow", 3: "ends in 3 days, on 2027-02-28", 4: "",
	} {
		st := Status{To: "2027-02-28", DaysLeft: days, Warn: days <= WarnDays}
		if got := st.Warning(); (want == "" && got != "") || !strings.Contains(got, want) {
			t.Errorf("%d days: %q, want %q", days, got, want)
		}
	}
}

func TestMachineCodeFrom(t *testing.T) {
	a := machineCodeFrom("4c4c4544-0042-3510-8051-b4c04f4e4d32")
	if !machineRe.MatchString(a) {
		t.Fatalf("%q is not a machine code", a)
	}
	if b := machineCodeFrom("4C4C4544-0042-3510-8051-B4C04F4E4D32"); a != b {
		t.Errorf("case changes the code: %s %s", a, b)
	}
	if c := machineCodeFrom("4c4c4544-0042-3510-8051-b4c04f4e4d33"); a == c {
		t.Error("two IDs give one code")
	}
}

func TestMachineCodeHere(t *testing.T) {
	m, err := MachineCode()
	if err != nil {
		t.Skip("no machine ID here:", err)
	}
	if !machineRe.MatchString(m) {
		t.Errorf("%q is not a machine code", m)
	}
}

// hotelDir writes a hotel folder whose .env names hotel; it returns the .env path.
func hotelDir(t *testing.T, hotel string) string {
	t.Helper()
	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	if err := os.WriteFile(env, []byte("OHIP_HOTEL_ID="+hotel+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return env
}

func testGate(t *testing.T, pub ed25519.PublicKey, now *time.Time) Gate {
	return Gate{PublicKey: pub, SeenPath: filepath.Join(t.TempDir(), "seen.json"),
		Now: func() time.Time { return *now }, Machine: func() (string, error) { return testMachine, nil }}
}

func TestGateInstallOpen(t *testing.T) {
	pub, priv := testKey(t)
	now := at("2027-01-10 08:00")
	g := testGate(t, pub, &now)
	env := hotelDir(t, "HRSSG")

	if _, _, err := g.Open(env); err == nil || !strings.Contains(err.Error(), "no licence for this hotel") {
		t.Fatalf("no file: err = %v", err)
	}
	if !strings.Contains(func() string { _, _, e := g.Open(env); return e.Error() }(), testMachine) {
		t.Error("the refusal does not give the machine code")
	}

	code, _ := Encode(testLicence(), priv)
	st, err := g.Install(env, code)
	if err != nil {
		t.Fatal(err)
	}
	if st.Hotel != "HRSSG" || st.DaysLeft != 49 {
		t.Errorf("status %+v", st)
	}
	st, done, err := g.Open(env)
	if err != nil {
		t.Fatal(err)
	}
	done()
	b, _ := os.ReadFile(g.SeenPath)
	if !strings.Contains(string(b), "L-0001") {
		t.Errorf("seen file %s", b)
	}

	// Another hotel's folder: the same code is refused and not saved.
	other := hotelDir(t, "PDXSIN")
	if _, err := g.Install(other, code); err == nil {
		t.Error("installed for another hotel")
	}
	if _, err := os.Stat(FilePath(other)); err == nil {
		t.Error("a refused code was saved")
	}
	// A changed file is refused.
	os.WriteFile(FilePath(env), []byte(strings.Replace(code, "A", "B", 1)), 0o600)
	if _, _, err := g.Open(env); err == nil {
		t.Error("a changed file opened the tool")
	}
}

func TestGateClockBack(t *testing.T) {
	pub, priv := testKey(t)
	now := at("2027-02-20 08:00")
	g := testGate(t, pub, &now)
	env := hotelDir(t, "HRSSG")
	code, _ := Encode(testLicence(), priv)
	if _, err := g.Install(env, code); err != nil {
		t.Fatal(err)
	}
	_, done, err := g.Open(env)
	if err != nil {
		t.Fatal(err)
	}
	done()
	now = at("2027-01-01 08:00") // the user turns the clock back
	if _, _, err := g.Open(env); err == nil || !strings.Contains(err.Error(), "behind the last date") {
		t.Errorf("err = %v", err)
	}
}

// A run that starts on the last day finishes; OPERA Cloud's date past the end, seen during
// the run, refuses the next command even when the PC clock is turned back to the last day.
func TestGateServerDate(t *testing.T) {
	pub, priv := testKey(t)
	now := at("2027-02-28 22:00")
	g := testGate(t, pub, &now)
	env := hotelDir(t, "HRSSG")
	code, _ := Encode(testLicence(), priv)
	if _, err := g.Install(env, code); err != nil {
		t.Fatal(err)
	}
	_, done, err := g.Open(env)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", at("2027-03-04 10:00").UTC().Format(http.TimeFormat))
	}))
	defer srv.Close()
	resp, err := (&http.Client{Transport: ServerDate(nil)}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	done() // the run finishes
	t.Cleanup(func() { serverMu.Lock(); serverMax = time.Time{}; serverMu.Unlock() })

	if _, _, err := g.Open(env); err == nil || !strings.Contains(err.Error(), "ended on 2027-02-28") {
		t.Fatalf("next command after OPERA Cloud's date passed the end: err = %v", err)
	}
}
