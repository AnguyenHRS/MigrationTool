package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// Industry test numbers only (hard rule 2): the sample card *1799 is replaced by the
// Mastercard test number.
const cliTestMC = "5555555555554444"

func cardSample(t *testing.T, dir string) string {
	t.Helper()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	b := strings.Replace(string(mustReadFile(t, "../../../testdata/samples/reservation/29525401.xml")), "XXXXXXXXXXXX1799", cliTestMC, 1)
	if err := os.WriteFile(filepath.Join(in, "29525401.xml"), []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return in
}

// TestLiveCardNumbers: on UAT the test number of the card type is sent, never the export's
// number; a production host gets the export's number; a type without a test number has none.
func TestLiveCardNumbers(t *testing.T) {
	dir := t.TempDir()
	v, skipped, _, _ := oxi.ReadCardNumbers(context.Background(), []string{filepath.Join(cardSample(t, dir), "29525401.xml")})
	if len(skipped) != 0 || !v.Has("29525401", "4444") {
		t.Fatalf("vault: skipped %v", skipped)
	}
	if n, ok := liveCardNumbers(v, true, nil)("29525401", "4444"); !ok || n != "5555555555554444" {
		t.Errorf("UAT number ok=%v", ok)
	}
	if n, ok := liveCardNumbers(v, false, nil)("29525401", "4444"); !ok || n != cliTestMC {
		t.Errorf("production number ok=%v", ok)
	}
	if _, ok := liveCardNumbers(v, true, nil)("29525401", "0000"); ok {
		t.Error("number for an unknown card")
	}
	// A masked or partial value is no guest card: as is on UAT too (decisions.md 2026-11-21).
	masked := filepath.Join(dir, "masked.xml")
	os.WriteFile(masked, []byte(`<Reservation xmlns="reservation.fidelio.5.0"><reservationID>7</reservationID>`+
		`<CreditCard><creditCardCode>MCW</creditCardCode><creditCardNumber>XXXXXXXXXXXX0408</creditCardNumber></CreditCard>`+
		`<CreditCard><creditCardCode>ZZ</creditCardCode><creditCardNumber>`+cliTestMC[:12]+`9999</creditCardNumber></CreditCard></Reservation>`), 0o644)
	mv, _, _, _ := oxi.ReadCardNumbers(context.Background(), []string{masked})
	for _, uat := range []bool{true, false} {
		if n, ok := liveCardNumbers(mv, uat, nil)("7", "0408"); !ok || n != "XXXXXXXXXXXX0408" {
			t.Errorf("masked value on uat=%v: %v %q", uat, ok, n)
		}
	}
	// A hotel's own V5 type (VAW) gets the test number of the number's brand on UAT
	// (decisions.md 2026-11-25); the brand of the number wins over the V5 type.
	own := filepath.Join(dir, "own.xml")
	os.WriteFile(own, []byte(`<Reservation xmlns="reservation.fidelio.5.0"><reservationID>8</reservationID>`+
		`<CreditCard><creditCardCode>VAW</creditCardCode><creditCardNumber>4012888888881881</creditCardNumber></CreditCard>`+
		`<CreditCard><creditCardCode>VA</creditCardCode><creditCardNumber>`+cliTestMC[:12]+`4444</creditCardNumber></CreditCard></Reservation>`), 0o644)
	ov, _, _, _ := oxi.ReadCardNumbers(context.Background(), []string{own})
	if n, ok := liveCardNumbers(ov, true, nil)("8", "1881"); !ok || n != "4111111111111111" {
		t.Errorf("VAW on UAT: %v %q", ok, n)
	}
	if n, ok := liveCardNumbers(ov, true, nil)("8", "4444"); !ok || n != "5555555555554444" {
		t.Errorf("MC number under V5 type VA on UAT: %v %q", ok, n)
	}
	// Phase 39a: a full (Luhn-valid) number with no known brand and the hotel's own type (VAW) has no test
	// number on UAT, unless cardBrands names its brand.
	odd := filepath.Join(dir, "odd.xml")
	os.WriteFile(odd, []byte(`<Reservation xmlns="reservation.fidelio.5.0"><reservationID>9</reservationID>`+
		`<CreditCard><creditCardCode>VAW</creditCardCode><creditCardNumber>7000000000011234</creditCardNumber></CreditCard></Reservation>`), 0o644)
	dv, _, _, _ := oxi.ReadCardNumbers(context.Background(), []string{odd})
	if _, ok := liveCardNumbers(dv, true, nil)("9", "1234"); ok {
		t.Error("VAW with no brand in its number got a UAT test number without cardBrands")
	}
	if n, ok := liveCardNumbers(dv, true, map[string]string{"VAW": "VA"})("9", "1234"); !ok || n != "4111111111111111" {
		t.Errorf("VAW through cardBrands on UAT: %v %q", ok, n)
	}
	if liveCardNumbers(nil, true, nil) != nil {
		t.Error("no vault must give no lookup")
	}
	for typ, want := range map[string]bool{"VA": true, "mc": true, "EC": true, "AX": true, "JC": true, "UP": true, "ZZ": false} {
		if _, ok := testCardNumber(typ); ok != want {
			t.Errorf("test number for %s: %v", typ, ok)
		}
	}
}

// TestWithCardNumbersOff: the setting off reads nothing and changes no option.
func TestWithCardNumbersOff(t *testing.T) {
	var opt transform.ReservationOptions
	var stderr bytes.Buffer
	v, _, _ := withCardNumbers(context.Background(), &opt, []string{"no-such-file.xml"}, config.Settings{}, nil, &stderr)
	if v != nil || stderr.Len() != 0 || opt.HasCardNumber != nil || opt.HasToken != nil {
		t.Errorf("setting off: %v %s", v, stderr.String())
	}
}

// TestCardNumbersBrokenFile: with postCardNumbers on, a file that cannot be read as XML does
// not stop validate or the dry run. It is reported as a file error (Failed in --files), the
// other files are still checked, and stderr names the file without quoting its content.
func TestCardNumbersBrokenFile(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "in")
	os.MkdirAll(folder, 0o755)
	broken := filepath.Join(folder, "broken.xml")
	os.WriteFile(broken, []byte(`<Reservation xmlns="reservation.fidelio.5.0"><CreditCard><creditCardNumber>`+cliTestMC), 0o644)
	ok := filepath.Join(folder, "ok.xml")
	os.WriteFile(ok, []byte(`<Profile xmlns="profile.fidelio.5.0" profileType="GUEST">`+
		`<IndividualName><nameSur>Phua</nameSur></IndividualName><mfResort>AJM</mfResort><mfResortProfileID>1</mfResortProfileID></Profile>`), 0o644)
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"postCardNumbers": true, "defaultLanguage": "E"}`), 0o644)
	out := filepath.Join(dir, "files.json")
	common := []string{"--env", filepath.Join(dir, "missing.env"), "--settings", settings,
		"--mapping", "../../../mapping", "--store", filepath.Join(dir, "store.db")}

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append(common, "validate", folder, "--offline", "--files", out), &stdout, &stderr)
	if code != exitProblems || !strings.Contains(stderr.String(), "card numbers of "+broken+" not read") || strings.Contains(stdout.String()+stderr.String(), cliTestMC) {
		t.Fatalf("exit %d\nout %s\nerr %s", code, stdout.String(), stderr.String())
	}
	var files map[string]string
	if raw, err := os.ReadFile(out); err != nil || json.Unmarshal(raw, &files) != nil {
		t.Fatalf("files.json: %v", err)
	}
	if files[filepath.ToSlash(broken)] != "Failed" || files[filepath.ToSlash(ok)] != "Ready" {
		t.Errorf("outcomes %v", files)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), append(common, "post", "--dry-run", folder), &stdout, &stderr); code == exitError {
		t.Errorf("dry run stopped: exit %d, err %s", code, stderr.String())
	}
}

// TestPostCardNumberNoLeak: with postCardNumbers on and no token file, the live request
// carries the number (the fake host is not UAT, so the export's number), while the output,
// the run folder and the store never do; a dry run writes the {{card:...}} placeholder only.
func TestPostCardNumberNoLeak(t *testing.T) {
	srv, fake := newLiveFake(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	in := cardSample(t, dir)
	storePath := filepath.Join(dir, "runs", "store.db")
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "postCardNumbers": true}`), 0o644)
	// No --tokens: the default token file is absent, so no card has a token.
	base := []string{"--env", env, "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue"}

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append(base, "post", "--dry-run", in), &stdout, &stderr)
	var dry struct{ Out string }
	if err := json.Unmarshal(stdout.Bytes(), &dry); err != nil || dry.Out == "" {
		t.Fatalf("dry run exit %d: %v\n%s\n%s", code, err, stdout.String(), stderr.String())
	}
	var placeholder bool
	scan(t, filepath.Join(filepath.Dir(storePath), filepath.Base(dry.Out)), func(name string, b []byte) {
		placeholder = placeholder || bytes.Contains(b, []byte("{{card:29525401:4444}}"))
	})
	if !placeholder {
		t.Error("dry-run requests lack the card placeholder")
	}

	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), append(base, "post", in), &stdout, &stderr)
	var s struct{ Out string }
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("post exit %d: %v\n%s\n%s", code, err, stdout.String(), stderr.String())
	}
	if len(fake.resBody) != 1 || !strings.Contains(fake.resBody[0], `"cardNumber":"`+cliTestMC+`"`) || !strings.Contains(fake.resBody[0], `"cardNumberMasked":"XXXXXXXXXXXX4444"`) {
		t.Fatalf("request does not carry the card number (exit %d): %s", code, stderr.String())
	}
	if bytes.Contains(stdout.Bytes(), []byte(cliTestMC)) || bytes.Contains(stderr.Bytes(), []byte(cliTestMC)) {
		t.Error("output holds the card number")
	}
	scan(t, filepath.Join(filepath.Dir(storePath), filepath.Base(s.Out)), nil) // run folders and store.db
}

// scan calls check for every file under root and fails when one holds the test number.
func scan(t *testing.T, root string, check func(name string, b []byte)) {
	t.Helper()
	runs := filepath.Dir(root)
	err := filepath.WalkDir(runs, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(cliTestMC)) {
			t.Errorf("%s holds the card number", p)
		}
		if check != nil {
			check(p, b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
