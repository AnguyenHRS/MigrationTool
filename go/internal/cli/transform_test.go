package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// transformArgs runs offline with no .env (hotel from mfResort) and Bangkok time, the
// settings the expected files were curated with: they predate the AR address copy that
// arAccounts adds to profiles with an AR number, so it is off here.
func transformArgs(t *testing.T, xml string) []string {
	return transformKindArgs(t, "profile", xml)
}

func transformKindArgs(t *testing.T, kind, xml string) []string {
	t.Helper()
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "arAccounts": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"transform", kind, "../../../testdata/samples/" + kind + "/" + xml,
	}
}

func TestTransformProfile(t *testing.T) {
	for _, tt := range []struct {
		id, wantStderr string
	}{
		{"49463", ""},                         // guest with a membership
		{"11214", "warning: mfBlacklist [R]"}, // company; unmapped restriction left out
	} {
		t.Run(tt.id, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), transformArgs(t, tt.id+".xml"), &stdout, &stderr)
			if code != exitOK {
				t.Fatalf("exit code = %d; stderr: %s", code, stderr.String())
			}
			want, err := os.ReadFile("../../../testdata/expected/profile/" + tt.id + ".json")
			if err != nil {
				t.Fatal(err)
			}
			want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
			if !bytes.Equal(stdout.Bytes(), want) {
				t.Errorf("stdout differs from expected:\n%s", stdout.String())
			}
			if !strings.Contains(stderr.String(), "using the V5 resort AJM") || !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q", stderr.String())
			}
		})
	}
}

func TestTransformUsage(t *testing.T) {
	for _, args := range [][]string{{"transform"}, {"transform", "booking", "x.xml"}, {"transform", "profile"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "usage") {
			t.Errorf("%v: code %d stderr %q", args, code, stderr.String())
		}
	}
}

// TestTransformReservation: the create body matches the expected file, and with a token file
// the token is checked but never printed (hard rule 2).
func TestTransformReservation(t *testing.T) {
	const fakeToken = "tok_TESTONLY_9f8e7d"
	tokenFile := filepath.Join(t.TempDir(), "tokens.csv")
	csv := "reservationId,last4,expiry,token\n28486651,2087,2026-08," + fakeToken + "\n"
	if err := os.WriteFile(tokenFile, []byte(csv), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../../testdata/expected/reservation/28486651.json")
	if err != nil {
		t.Fatal(err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))

	var stdout, stderr bytes.Buffer
	args := append([]string{"--tokens", tokenFile}, transformKindArgs(t, "reservation", "28486651.xml")...)
	if code := run(context.Background(), args, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit code = %d; stderr: %s", code, stderr.String())
	}
	if !bytes.Equal(stdout.Bytes(), want) {
		t.Errorf("stdout differs from expected:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String()+stderr.String(), fakeToken) {
		t.Error("token printed")
	}

	// A token file named explicitly must exist.
	stdout.Reset()
	stderr.Reset()
	args = append([]string{"--tokens", filepath.Join(t.TempDir(), "missing.csv")}, transformKindArgs(t, "reservation", "28486651.xml")...)
	if code := run(context.Background(), args, &stdout, &stderr); code != exitError {
		t.Errorf("missing explicit token file: exit %d, stderr %q", code, stderr.String())
	}

	// A profile file given as a reservation is refused.
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), transformKindArgs(t, "reservation", "../profile/49463.xml"), &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "49463.xml is a profile file, not a reservation") {
		t.Errorf("wrong kind: exit %d, stderr %q", code, stderr.String())
	}
}

func TestTransformReservationUpdate(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := append(transformKindArgs(t, "reservation", "28486651.xml"), "--update")
	if code := run(context.Background(), args, &stdout, &stderr); code != exitOK || stdout.Len() != 0 || !strings.Contains(stderr.String(), "nothing to update") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	stderr.Reset()
	if code := run(context.Background(), append(transformArgs(t, "49463.xml"), "--update"), &stdout, &stderr); code != exitError {
		t.Errorf("profile --update: exit %d", code)
	}
}

// TestTransformRate: against the shared catalogue (another property's codes) the KIBKK1 rate
// codes do not resolve: the body is printed without them, each is reported, exit 1. The rate
// golden test (transform package) covers the full bodies.
func TestTransformRate(t *testing.T) {
	for _, tc := range []struct {
		flag, wantOut string
	}{
		{"", `"ratePlanCode": "BNB"`},
		{"--schedules", `"ratePlanScheduleList"`},
	} {
		args := transformKindArgs(t, "rate", "kibkk1.rate.197379736.xml")
		if tc.flag != "" {
			args = append(args, tc.flag)
		}
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args, &stdout, &stderr)
		if code != exitProblems || !strings.Contains(stdout.String(), tc.wantOut) {
			t.Errorf("%q: exit %d stdout %s", tc.flag, code, stdout.String())
		}
		if !strings.Contains(stderr.String(), "using the V5 resort KIBKK1") || !strings.Contains(stderr.String(), "error: ") ||
			strings.Contains(stdout.String(), `""`) {
			t.Errorf("%q: stderr %q", tc.flag, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	args := append(transformKindArgs(t, "profile", "49463.xml"), "--schedules")
	if code := run(context.Background(), args, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "--schedules applies to rates only") {
		t.Errorf("--schedules on a profile: exit %d stderr %q", code, stderr.String())
	}
}

// TestTransformRestriction: the sample folder is replayed as one export and prints the
// signed-off result; --business-date is checked and limited to restrictions.
// TestTransformPackage: the postPackage body keeps every V5 detail with its dates, the 2020
// detail of BF4$ included (decisions.md 2026-11-24); --business-date is for restrictions only.
func TestTransformPackage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := transformKindArgs(t, "package", "eh.packages.1533.xml")
	code := run(context.Background(), args, &stdout, &stderr)
	out := stdout.String()
	if code != exitProblems || !strings.Contains(out, `"code": "BF4$"`) || !strings.Contains(out, `"startDate": "2020-11-03"`) ||
		!strings.Contains(out, `"startDate": "2020-12-01"`) || strings.Contains(out, `""`) {
		t.Errorf("exit %d stdout %s", code, out)
	}
	if strings.Contains(stderr.String(), "not migrated") || strings.Contains(stderr.String(), "posted from") {
		t.Errorf("stderr %q", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	args = append(transformKindArgs(t, "package", "eh.packages.1533.xml"), "--business-date", "2025-11-20")
	if code := run(context.Background(), args, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "restrictions only") {
		t.Errorf("--business-date on a package: exit %d stderr %q", code, stderr.String())
	}
}

func TestTransformRestriction(t *testing.T) {
	args := transformKindArgs(t, "restriction", "")
	args[len(args)-1] = strings.TrimSuffix(args[len(args)-1], "/")
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit code = %d; stderr: %s", code, stderr.String())
	}
	want, err := os.ReadFile("../../../testdata/expected/restriction/result.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stdout.Bytes(), bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
		t.Errorf("stdout differs from expected:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "[S_OPEN]: meaning not confirmed") {
		t.Errorf("stderr = %q", stderr.String())
	}

	for _, tc := range []struct {
		kind, date string
	}{{"restriction", "2027-13-01"}, {"rate", "2027-01-01"}} {
		args := transformKindArgs(t, tc.kind, "x.xml")
		args = append(args, "--business-date", tc.date)
		stdout.Reset()
		stderr.Reset()
		if code := run(context.Background(), args, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "--business-date") {
			t.Errorf("%s %s: exit %d, stderr %q", tc.kind, tc.date, code, stderr.String())
		}
	}
}

// TestTransformPackageGroup (phase 39): a GROUP file prints the postPackageGroup body; an
// unmapped member is an error and no body is printed.
func TestTransformPackageGroup(t *testing.T) {
	write := func(members ...string) string {
		var list string
		for _, m := range members {
			list += "<packageList>" + m + "</packageList>"
		}
		path := filepath.Join(t.TempDir(), "eh.packages.1900.xml")
		src := `<?xml version = "1.0" encoding = "UTF-8"?><?Label EH|PACKAGES|1900|SUCCESS?>` +
			`<Package xmlns="packages.fidelio.3.0" packageAction="SYNCHRONIZE" packageElement="GROUP"><hotelCode>EH</hotelCode>` +
			`<packageCode>GRP</packageCode><packageDescription>Test group</packageDescription>` + list +
			`<sellSeparate>1</sellSeparate><containsInactiveDetails>1</containsInactiveDetails></Package>`
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	args := transformKindArgs(t, "package", "eh.packages.1533.xml")
	args[len(args)-1] = write("BFA-IA2P", "BFA-IBN")
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	if out := stdout.String(); code != exitOK || !strings.Contains(out, `"code": "GRP"`) || !strings.Contains(out, `"code": "BFA-IBN"`) || strings.Contains(out, `""`) {
		t.Errorf("exit %d stdout %s stderr %s", code, out, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	args[len(args)-1] = write("BFA-IA2P", "NOPE")
	if code := run(context.Background(), args, &stdout, &stderr); code == exitOK || !strings.Contains(stderr.String(), "packageList[2]") {
		t.Errorf("unmapped: exit %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
}
