package ui

import (
	"encoding/json"
	"errors"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/postcheck"
)

// ChildBuckets is the "Child ages" section of the Connection screen (phases 26a and 26b): the
// buckets in use, when they were loaded from OPERA Cloud, and the switch "Allow amending child
// ages from the extract" with its two fields.
type ChildBuckets struct {
	Buckets [][]int `json:"buckets"` // in use: saved, or the default
	Loaded  string  `json:"loaded"`  // childBucketsLoaded; "" = not loaded
	Amend   bool    `json:"amend"`   // amendChildAges
	// BucketAges is childBucketAges (one age per V5 bucket); empty = not set (each bucket's max).
	BucketAges []int `json:"bucketAges"`
	// DefaultAges are the ages used while BucketAges is not set (settings.BucketAges).
	DefaultAges []int `json:"defaultAges"`
	NoBucket    *int  `json:"noBucket"` // childAgeNoBucket; nil = not set
}

// ChildBucketSettings reads the buckets in use from the settings file. No call.
func (a *App) ChildBucketSettings() (ChildBuckets, error) {
	if err := a.licensed(); err != nil {
		return ChildBuckets{}, err
	}
	s, err := config.LoadSettings(a.abs(a.paths.Settings))
	if err != nil {
		return ChildBuckets{}, err
	}
	b := s.ChildBuckets
	if b == nil {
		b = [][]int{}
	}
	ages := s.ChildBucketAges
	if ages == nil {
		ages = []int{}
	}
	def := []int{}
	if s.ChildBucketAges == nil {
		def = s.BucketAges()
	}
	return ChildBuckets{Buckets: b, Loaded: s.ChildBucketsLoaded, Amend: s.AmendChildAges,
		BucketAges: ages, DefaultAges: def, NoBucket: s.ChildAgeNoBucket}, nil
}

// SetChildAges writes the switch amendChildAges and its two fields, childBucketAges (empty =
// removed: each bucket's max) and childAgeNoBucket (nil = removed). No day code (docs/child-ages.md
// "Connection screen": nothing leaves the hotel's data, and Verify lists every amended age). It
// refuses to switch on while the buckets are not loaded from OPERA Cloud: ages are never fitted
// to buckets OPERA Cloud did not give. The settings loader checks the ages (1-5, each 0-17).
func (a *App) SetChildAges(on bool, bucketAges []int, noBucket *int) (ChildBuckets, error) {
	if err := a.licensed(); err != nil {
		return ChildBuckets{}, err
	}
	s, err := config.LoadSettings(a.abs(a.paths.Settings))
	if err != nil {
		return ChildBuckets{}, err
	}
	if on && s.ChildBucketsLoaded == "" {
		return ChildBuckets{}, errors.New("the child buckets are not loaded from OPERA Cloud yet: connect in Step 1 first; the switch stays off")
	}
	err = a.updateSettings(func(set func(key string, v any, empty bool)) {
		set("amendChildAges", true, !on)
		set("childBucketAges", bucketAges, len(bucketAges) == 0)
		set("childAgeNoBucket", noBucket, noBucket == nil)
	})
	if err != nil {
		return ChildBuckets{}, err
	}
	return a.ChildBucketSettings()
}

// syncChildBuckets saves OPERA Cloud's child buckets that the settings check read (user,
// 2026-11-16: loaded and saved by themselves, no button) when the saved ones differ or were
// never loaded, and turns the check's item into what is now true. A save the settings loader
// refuses (a settings file it no longer reads) leaves the file and the item as they were, with
// the reason. It returns the exit code the check has after the save.
func (a *App) syncChildBuckets(r Result) Result {
	var fields []postcheck.Field
	if r.ExitCode == 2 || json.Unmarshal(r.Output, &fields) != nil {
		return r
	}
	changed, saved := false, false
	for i, f := range fields {
		if f.Key != postcheck.KeyChildBuckets || f.Cloud == nil || (f.Status != postcheck.StatusDiffers && f.Status != postcheck.StatusNotLoaded) {
			continue
		}
		at := today().Format(time.RFC3339)
		if err := a.saveChildBuckets(*f.Cloud, at); err != nil {
			fields[i].Message += "; not saved: " + err.Error()
		} else {
			s, _ := config.LoadSettings(a.abs(a.paths.Settings))
			fields[i] = postcheck.CheckChildBuckets(s, *f.Cloud, "")
			fields[i].Message = "loaded from OPERA Cloud and saved (was " + f.Value + ")"
			saved = true
		}
		changed = true
	}
	if !changed {
		return r
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return r
	}
	r.Output = out
	// A difference saved is no longer a problem; other values not in OPERA Cloud still are.
	if saved && r.ExitCode == 1 && !postcheck.HasProblems(fields) {
		r.ExitCode = 0
	}
	return r
}

// saveChildBuckets writes childBuckets ([] = off in OPERA Cloud) and childBucketsLoaded, every
// other key kept.
func (a *App) saveChildBuckets(buckets [][]int, readAt string) error {
	if _, err := time.Parse(time.RFC3339, readAt); err != nil {
		return errors.New("no read time")
	}
	if buckets == nil {
		buckets = [][]int{}
	}
	return a.updateSettings(func(set func(key string, v any, empty bool)) {
		set("childBuckets", buckets, false)
		set("childBucketsLoaded", readAt, false)
	})
}
