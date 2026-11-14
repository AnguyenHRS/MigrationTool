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
	v, err := oxi.ReadCardNumbers([]string{filepath.Join(cardSample(t, dir), "29525401.xml")})
	if err != nil || !v.Has("29525401", "4444") {
		t.Fatalf("vault: %v", err)
	}
	if n, ok := liveCardNumbers(v, true)("29525401", "4444"); !ok || n != "5555555555554444" {
		t.Errorf("UAT number ok=%v", ok)
	}
	if n, ok := liveCardNumbers(v, false)("29525401", "4444"); !ok || n != cliTestMC {
		t.Errorf("production number ok=%v", ok)
	}
	if _, ok := liveCardNumbers(v, true)("29525401", "0000"); ok {
		t.Error("number for an unknown card")
	}
	if liveCardNumbers(nil, true) != nil {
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
	v, err := withCardNumbers(&opt, []string{"no-such-file.xml"}, config.Settings{})
	if v != nil || err != nil || opt.HasCardNumber != nil || opt.HasToken != nil {
		t.Errorf("setting off: %v %v", v, err)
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
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "postCardNumbers": true}`), 0o644)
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
