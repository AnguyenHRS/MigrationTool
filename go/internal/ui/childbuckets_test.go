package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
		if err := a.updateSettings(func(set func(string, any, bool)) {
			set("childBucketAges", []int{9, 12, 15}, false)
		}); err != nil {
			t.Fatal(err)
		}
		before := readFile(t, root)
		checkOutput(a, 1, `{"cloud":[[0,5],[6,11]],"key":"childBuckets","status":"notLoaded","message":"not loaded","value":"0–9, 10–12, 13–15"}`)
		r, _ := a.CheckPostingSettings()
		if f := bucketItem(t, r); f["status"] != "notLoaded" || !strings.Contains(f["message"].(string), "not saved: ") || !strings.Contains(f["message"].(string), "childBucketAges") {
			t.Errorf("item %v", f)
		}
		if readFile(t, root) != before || r.ExitCode != 1 {
			t.Errorf("file changed or exit %d", r.ExitCode)
		}
	})
}
