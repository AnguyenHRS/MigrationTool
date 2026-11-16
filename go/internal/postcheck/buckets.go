package postcheck

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"oxi2ohip/internal/config"
)

// The child buckets item of `settings check` (phase 26a): the saved childBuckets compared with
// the buckets OPERA Cloud has (OPERA Controls, getOperaSettings).
const (
	KeyChildBuckets  = "childBuckets"
	ListChildBuckets = "childBuckets"
	// StatusDiffers: buckets loaded from OPERA Cloud earlier no longer match OPERA Cloud's.
	StatusDiffers = "differs"
	// StatusNotLoaded: the buckets in use were never loaded from OPERA Cloud (default or typed).
	StatusNotLoaded = "notLoaded"
)

// loadFix points to Step 1, which saves the buckets by itself (user, 2026-11-16).
const loadFix = "Open Step 1 Connect in the app: OPERA Cloud's child buckets are read and saved there by themselves (if not, the reason is shown under Child ages)."

// FormatBuckets writes buckets as on the Connection screen: "0–6, 7–12, 13–18", or "off".
func FormatBuckets(b [][]int) string {
	if len(b) == 0 {
		return "off"
	}
	parts := make([]string, len(b))
	for i, r := range b {
		if len(r) == 2 {
			parts[i] = fmt.Sprintf("%d–%d", r[0], r[1])
		}
	}
	return strings.Join(parts, ", ")
}

// CheckChildBuckets is pure: the settings, OPERA Cloud's buckets and the read error in. A read
// error wins over the buckets; cloud nil without an error means not read either.
func CheckChildBuckets(s config.Settings, cloud [][]int, readErr string) Field {
	saved := s.ChildBuckets
	if saved == nil {
		saved = [][]int{}
	}
	f := Field{Key: KeyChildBuckets, Label: "Child buckets", List: ListChildBuckets, Value: FormatBuckets(saved)}
	if readErr != "" || cloud == nil {
		if readErr == "" {
			readErr = "not read"
		}
		f.Status = StatusUnread
		f.Message = fmt.Sprintf("not checked: OPERA Cloud's child buckets could not be read (%s)", readErr)
		return f
	}
	f.Cloud = &cloud
	same := reflect.DeepEqual(saved, cloud)
	switch {
	case s.ChildBucketsLoaded == "":
		f.Status = StatusNotLoaded
		f.Message = "not loaded from OPERA Cloud: the buckets in use are " + FormatBuckets(saved)
		if same {
			f.Message += ", the same as OPERA Cloud's"
		} else {
			f.Message += "; OPERA Cloud has " + FormatBuckets(cloud)
		}
		f.Fix = loadFix
	case same:
		f.Status, f.Message = StatusOK, "the same as OPERA Cloud's, loaded on "+loadedOn(s.ChildBucketsLoaded)
	default:
		f.Status = StatusDiffers
		f.Message = fmt.Sprintf("the saved buckets (%s, loaded on %s) differ from OPERA Cloud's (%s)", FormatBuckets(saved), loadedOn(s.ChildBucketsLoaded), FormatBuckets(cloud))
		f.Fix = loadFix
	}
	return f
}

// loadedOn shows the load time as the hotel reads it.
func loadedOn(rfc string) string {
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return rfc
	}
	return t.Format("2006-01-02 15:04")
}

// HasProblems tells whether `settings check` exits 1: a value not in OPERA Cloud, or saved
// child buckets that differ from OPERA Cloud's.
func HasProblems(fs []Field) bool {
	for _, f := range fs {
		if f.Status == StatusNotInCloud || f.Status == StatusDiffers {
			return true
		}
	}
	return false
}
