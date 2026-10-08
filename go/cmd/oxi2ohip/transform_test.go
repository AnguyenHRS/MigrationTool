package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// transformArgs runs offline with no .env (hotel from mfResort) and Bangkok time, the
// settings the expected files were curated with.
func transformArgs(t *testing.T, xml string) []string {
	t.Helper()
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"transform", "profile", "../../../testdata/samples/profile/" + xml,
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
	for _, args := range [][]string{{"transform"}, {"transform", "reservation", "x.xml"}, {"transform", "profile"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "usage") {
			t.Errorf("%v: code %d stderr %q", args, code, stderr.String())
		}
	}
}
