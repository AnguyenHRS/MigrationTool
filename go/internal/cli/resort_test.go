package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// TestPostRecordsResort (phase 50): the store's first post records the V5 resort of its
// export (local fake behind a UAT-shaped host, nothing sent to OPERA Cloud); validate then
// warns, without an error, on an export of another resort in the folder.
func TestPostRecordsResort(t *testing.T) {
	h, _ := liveFakeHandler()
	env := breakerHost(t, h)
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	for _, id := range []string{"49463", "11214"} {
		os.WriteFile(filepath.Join(in, id+".xml"), mustReadFile(t, "../../../testdata/samples/profile/"+id+".xml"), 0o644)
	}
	storePath := filepath.Join(dir, "runs", "store.db")
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "workers": 2}`), 0o644)
	common := []string{"--env", env, "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue"}

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), append(common, "post", in), &stdout, &stderr); code != exitOK {
		t.Fatalf("post exit %d: %s", code, stderr.String())
	}
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.V5Resort(context.Background())
	st.Close()
	if err != nil || r != "AJM" {
		t.Fatalf("recorded resort %q, %v; want AJM", r, err)
	}

	// The resort warnings of an offline validate of the folder (exit 0: warnings only).
	validate := func() []map[string]any {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if code := run(context.Background(), append(common, "validate", in, "--offline"), &stdout, &stderr); code != exitOK {
			t.Fatalf("validate exit %d: %s\n%s", code, stdout.String(), stderr.String())
		}
		var issues []map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &issues); err != nil {
			t.Fatalf("validate output: %v\n%s", err, stdout.String())
		}
		var out []map[string]any
		for _, i := range issues {
			if p, _ := i["problem"].(string); strings.Contains(p, "V5 resort") {
				out = append(out, i)
			}
		}
		return out
	}
	if got := validate(); len(got) != 0 {
		t.Fatalf("one resort, the recorded one: %v", got)
	}
	other := strings.ReplaceAll(string(mustReadFile(t, "../../../testdata/samples/profile/15464.xml")), "<mfResort>AJM</mfResort>", "<mfResort>OGP</mfResort>")
	os.WriteFile(filepath.Join(in, "15464.xml"), []byte(other), 0o644)
	got := validate()
	if len(got) != 2 {
		t.Fatalf("got %v, want the folder warning and the first-post warning", got)
	}
	for _, want := range []string{"2 V5 resorts", "first post was for V5 resort AJM"} { // in validate's sort order or not
		found := false
		for _, i := range got {
			if p, _ := i["problem"].(string); i["severity"] == "warning" && strings.Contains(p, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning with %q in %v", want, got)
		}
	}
}
