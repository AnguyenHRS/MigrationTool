package postcheck

import (
	"encoding/json"
	"strings"
	"testing"

	"oxi2ohip/internal/config"
)

// TestCheckChildBuckets (phase 26a): the saved child buckets against OPERA Cloud's.
func TestCheckChildBuckets(t *testing.T) {
	hrssg := [][]int{{0, 6}, {7, 12}, {13, 18}}
	loaded := "2026-11-16T10:30:00+07:00"
	tests := []struct {
		name    string
		s       config.Settings
		cloud   [][]int
		readErr string
		status  string
		msg     string
		problem bool
	}{
		{"loaded and the same", config.Settings{ChildBuckets: hrssg, ChildBucketsLoaded: loaded}, hrssg, "", StatusOK, "loaded on 2026-11-16 10:30", false},
		{"loaded, cloud changed", config.Settings{ChildBuckets: [][]int{{0, 5}, {6, 11}}, ChildBucketsLoaded: loaded}, hrssg, "", StatusDiffers, "(0–5, 6–11, loaded on 2026-11-16 10:30) differ from OPERA Cloud's (0–6, 7–12, 13–18)", true},
		{"loaded off, cloud on", config.Settings{ChildBuckets: [][]int{}, ChildBucketsLoaded: loaded}, hrssg, "", StatusDiffers, "saved buckets (off,", true},
		{"loaded off, cloud off", config.Settings{ChildBuckets: [][]int{}, ChildBucketsLoaded: loaded}, [][]int{}, "", StatusOK, "the same", false},
		{"default, not loaded", config.DefaultSettings(), hrssg, "", StatusNotLoaded, "the buckets in use are 0–9, 10–12, 13–15; OPERA Cloud has 0–6, 7–12, 13–18", false},
		{"typed like the cloud", config.Settings{ChildBuckets: hrssg}, hrssg, "", StatusNotLoaded, "the same as OPERA Cloud's", false},
		{"read failed", config.Settings{ChildBuckets: hrssg, ChildBucketsLoaded: loaded}, nil, "HTTP 500", StatusUnread, "could not be read (HTTP 500)", false},
	}
	for _, tt := range tests {
		f := CheckChildBuckets(tt.s, tt.cloud, tt.readErr)
		if f.Key != "childBuckets" || f.Status != tt.status || !strings.Contains(f.Message, tt.msg) {
			t.Errorf("%s: %+v", tt.name, f)
		}
		if (f.Status == StatusDiffers || f.Status == StatusNotLoaded) != strings.Contains(f.Fix, "Open Step 1 Connect") {
			t.Errorf("%s: fix %q", tt.name, f.Fix)
		}
		if (f.Cloud != nil) != (tt.status != StatusUnread) {
			t.Errorf("%s: cloud %v", tt.name, f.Cloud)
		}
		if HasProblems([]Field{f}) != tt.problem {
			t.Errorf("%s: HasProblems = %v", tt.name, !tt.problem)
		}
	}
	// Buckets off in OPERA Cloud are sent as [], not left out.
	b, _ := json.Marshal(CheckChildBuckets(config.Settings{ChildBucketsLoaded: loaded}, [][]int{}, ""))
	if !strings.Contains(string(b), `"cloud":[]`) || !strings.Contains(string(b), `"value":"off"`) {
		t.Errorf("off: %s", b)
	}
	if !HasProblems([]Field{{Status: StatusNotInCloud}}) || HasProblems([]Field{{Status: StatusEmpty}}) {
		t.Error("HasProblems")
	}
}
