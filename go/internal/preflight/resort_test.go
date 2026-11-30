package preflight

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/transform"
)

// resortFolder writes copies of a profile and a reservation sample (both of V5 resort AJM)
// with the resort of each name replaced; "" keeps AJM. A name ending in .bad is not XML.
func resortFolder(t *testing.T, files map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join(testdataDir, "samples", p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	profile, reservation := read("profile/11214.xml"), read("reservation/28486651.xml")
	var out []string
	for name, resort := range files {
		body := "not xml"
		if !strings.HasSuffix(name, ".bad") {
			body = profile
			if strings.HasPrefix(name, "res") {
				body = reservation
			}
			if resort != "" {
				body = strings.ReplaceAll(body, "<mfResort>AJM</mfResort>", "<mfResort>"+resort+"</mfResort>")
				body = strings.ReplaceAll(body, "<hotelCode>AJM</hotelCode>", "<hotelCode>"+resort+"</hotelCode>")
			}
		}
		p := filepath.Join(dir, name+".xml")
		writeFile(t, p, body)
		out = append(out, p)
	}
	return out
}

// TestResortIssues (phase 50): exports of two resorts in one folder and an export of another
// resort than the job store's first post are warnings; files of one resort, or of the
// recorded one, are not; unreadable files are left out.
func TestResortIssues(t *testing.T) {
	tests := []struct {
		name     string
		files    map[string]string
		recorded string
		want     []string // parts of each warning, in order
	}{
		{"one resort", map[string]string{"p1": "", "res1": "", "x.bad": ""}, "", nil},
		{"one resort, the recorded one", map[string]string{"p1": "", "res1": ""}, "ajm", nil},
		{"two resorts in one folder", map[string]string{"p1": "", "p2": "", "res1": "OGP"}, "",
			[]string{"2 V5 resorts: AJM (2 files), OGP (1 file: res1.xml)"}},
		{"another resort than the first post", map[string]string{"p1": "OGP", "p2": "OGP", "p3": "OGP", "p4": "OGP"}, "AJM",
			[]string{"V5 resort OGP (4 files: p1.xml, p2.xml, p3.xml, 1 more), but this job store's first post was for V5 resort AJM"}},
		{"both", map[string]string{"p1": "", "res1": "OGP"}, "AJM",
			[]string{"2 V5 resorts: AJM (1 file), OGP (1 file: res1.xml)", "V5 resort OGP (1 file: res1.xml)"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResortIssues(context.Background(), resortFolder(t, tc.files), tc.recorded)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d issues %+v, want %d", len(got), got, len(tc.want))
			}
			for i, w := range tc.want {
				if got[i].Severity != transform.SeverityWarning || !strings.Contains(got[i].Problem, w) {
					t.Errorf("issue %d: %s %q, want a warning with %q", i, got[i].Severity, got[i].Problem, w)
				}
			}
		})
	}
}

// TestMostCommonResort: the resort a post records is the one most files have, ties by code.
func TestMostCommonResort(t *testing.T) {
	ctx := context.Background()
	if r := MostCommonResort(ctx, resortFolder(t, map[string]string{"p1": "OGP", "p2": "", "res1": ""})); r != "AJM" {
		t.Errorf("most common %q, want AJM", r)
	}
	if r := MostCommonResort(ctx, resortFolder(t, map[string]string{"p1": "OGP", "p2": ""})); r != "AJM" {
		t.Errorf("tie %q, want AJM", r)
	}
	if r := MostCommonResort(ctx, resortFolder(t, map[string]string{"x.bad": ""})); r != "" {
		t.Errorf("no readable file: %q", r)
	}
}
