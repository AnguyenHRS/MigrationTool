package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// checkOutput stubs `settings check` with one posting field and the given childBuckets item.
func checkOutput(a *App, exit int, item string) {
	a.run = func(_ context.Context, _ []string, stdout, _ io.Writer) int {
		fmt.Fprintf(stdout, `[{"key":"cashierId","status":"empty"},%s]`, item)
		return exit
	}
}

func bucketItem(t *testing.T, r Result) map[string]any {
	t.Helper()
	var fields []map[string]any
	if err := json.Unmarshal(r.Output, &fields); err != nil || len(fields) != 2 {
		t.Fatalf("output %s: %v", r.Output, err)
	}
	return fields[1]
}

// TestCheckPostingSettingsSavesChildBuckets (phase 26a, user 2026-11-16: no Load button): the
// check Step 1 runs saves OPERA Cloud's buckets when they were never loaded or differ, and its
// item then says so; buckets that match, or that could not be read, write nothing.
func TestCheckPostingSettingsSavesChildBuckets(t *testing.T) {
	defer func(f func() time.Time) { today = f }(today)
	today = func() time.Time { return time.Date(2026, 11, 16, 10, 30, 0, 0, time.UTC) }
	hrssg := `"cloud":[[0,6],[7,12],[13,18]],"key":"childBuckets","list":"childBuckets"`

	t.Run("not loaded: saved", func(t *testing.T) {
		a, _, root := testApp(t)
		checkOutput(a, 0, `{`+hrssg+`,"status":"notLoaded","value":"0–9, 10–12, 13–15"}`)
		r, err := a.CheckPostingSettings()
		if err != nil || r.ExitCode != 0 {
			t.Fatalf("%+v %v", r, err)
		}
		if f := bucketItem(t, r); f["status"] != "ok" || !strings.Contains(f["message"].(string), "saved (was 0–9, 10–12, 13–15)") || f["value"] != "0–6, 7–12, 13–18" {
			t.Errorf("item %v", f)
		}
		got, _ := a.ChildBucketSettings()
		if !reflect.DeepEqual(got.Buckets, [][]int{{0, 6}, {7, 12}, {13, 18}}) || got.Loaded != "2026-11-16T10:30:00Z" {
			t.Errorf("saved %+v", got)
		}
		if file := readFile(t, root); !strings.Contains(file, `"workers": 2`) || !strings.Contains(file, `"cancellationSync": true`) {
			t.Errorf("other keys lost:\n%s", file)
		}
	})

	t.Run("differs: saved, exit 1 cleared", func(t *testing.T) {
		a, _, _ := testApp(t)
		checkOutput(a, 1, `{`+hrssg+`,"status":"differs","value":"0–5, 6–11"}`)
		r, _ := a.CheckPostingSettings()
		if f := bucketItem(t, r); r.ExitCode != 0 || f["status"] != "ok" {
			t.Errorf("exit %d, item %v", r.ExitCode, f)
		}
	})

	t.Run("off in OPERA Cloud: [] saved", func(t *testing.T) {
		a, _, root := testApp(t)
		checkOutput(a, 0, `{"cloud":[],"key":"childBuckets","status":"notLoaded","value":"0–9, 10–12, 13–15"}`)
		a.CheckPostingSettings()
		if got, _ := a.ChildBucketSettings(); len(got.Buckets) != 0 || got.Loaded == "" || !strings.Contains(readFile(t, root), `"childBuckets": []`) {
			t.Errorf("off: %+v", got)
		}
	})

	for _, tt := range []struct{ name, item string }{
		{"same: nothing written", `{` + hrssg + `,"status":"ok","value":"0–6, 7–12, 13–18"}`},
		{"not read: nothing written", `{"key":"childBuckets","status":"unread","message":"not checked"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, _, root := testApp(t)
			before := readFile(t, root)
			checkOutput(a, 0, tt.item)
			r, _ := a.CheckPostingSettings()
			if readFile(t, root) != before || !strings.Contains(string(r.Output), tt.item) {
				t.Errorf("file or output changed: %s", r.Output)
			}
		})
	}

	t.Run("a save the loader refuses: file kept, reason shown", func(t *testing.T) {
		a, _, root := testApp(t)
		// A file the loader no longer reads (since 26b, childBucketAges is per V5 bucket, so
		// new buckets can no longer make it invalid).
		if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"workers":0}`), 0o644); err != nil {
			t.Fatal(err)
		}
		before := readFile(t, root)
		checkOutput(a, 1, `{"cloud":[[0,5],[6,11]],"key":"childBuckets","status":"notLoaded","message":"not loaded","value":"0–9, 10–12, 13–15"}`)
		r, _ := a.CheckPostingSettings()
		if f := bucketItem(t, r); f["status"] != "notLoaded" || !strings.Contains(f["message"].(string), "not saved: ") || !strings.Contains(f["message"].(string), "workers") {
			t.Errorf("item %v", f)
		}
		if readFile(t, root) != before || r.ExitCode != 1 {
			t.Errorf("file changed or exit %d", r.ExitCode)
		}
	})
}

// TestSetChildAges: the switch "Allow amending child ages from the extract" (phase 26b) is
// refused while the buckets are not loaded (file unchanged); on, it writes the switch and its
// two fields; off with empty fields removes the keys.
func TestSetChildAges(t *testing.T) {
	a, _, root := testApp(t)
	before := readFile(t, root)
	eight := 8
	if _, err := a.SetChildAges(true, []int{5, 12}, &eight); err == nil || !strings.Contains(err.Error(), "not loaded") {
		t.Errorf("on while not loaded: %v", err)
	}
	if readFile(t, root) != before {
		t.Error("a refused switch changed the file")
	}
	if c, _ := a.ChildBucketSettings(); c.Amend || !reflect.DeepEqual(c.DefaultAges, []int{9, 12, 15}) || len(c.BucketAges) != 0 {
		t.Errorf("defaults: %+v", c)
	}

	if err := a.saveChildBuckets([][]int{{0, 6}, {7, 12}, {13, 18}}, "2026-11-16T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	c, err := a.SetChildAges(true, []int{5, 12}, &eight)
	if err != nil || !c.Amend || !reflect.DeepEqual(c.BucketAges, []int{5, 12}) || c.NoBucket == nil || *c.NoBucket != 8 || len(c.DefaultAges) != 0 {
		t.Fatalf("on: %+v %v", c, err)
	}
	for _, k := range []string{`"amendChildAges": true`, `"childBucketAges": [`, `"childAgeNoBucket": 8`, `"workers": 2`} {
		if !strings.Contains(readFile(t, root), k) {
			t.Errorf("file lacks %s: %s", k, readFile(t, root))
		}
	}
	// An age the loader refuses writes nothing.
	saved := readFile(t, root)
	if _, err := a.SetChildAges(true, []int{5, 19}, nil); err == nil || readFile(t, root) != saved {
		t.Errorf("age 19: %v", err)
	}
	c, err = a.SetChildAges(false, nil, nil)
	if err != nil || c.Amend || c.NoBucket != nil {
		t.Fatalf("off: %+v %v", c, err)
	}
	for _, k := range []string{"amendChildAges", "childBucketAges", "childAgeNoBucket"} {
		if strings.Contains(readFile(t, root), k) {
			t.Errorf("off kept %s", k)
		}
	}
}
