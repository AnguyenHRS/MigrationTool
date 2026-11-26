package orchestrator

import (
	"context"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/store"
)

// Phase 39c (user, 2026-11-26): a post's result in files. Each file counts once, under the kind
// of its own record (a reservation file under reservation; the guest profile inside it is not
// counted), so the kinds add up to the files processed. The other steps (shares, fixed charges,
// block links, ...) stay in the counts per kind, the problems and the report.

// FileKindCounts are the files of one kind processed by a post. Fields are in sorted key order.
type FileKindCounts struct {
	Created  int `json:"created,omitempty"`  // its own records all in OPERA Cloud, one of them created by this post
	Failed   int `json:"failed,omitempty"`   // an own record not in OPERA Cloud (file Failed)
	Ignored  int `json:"ignored,omitempty"`  // nothing left to migrate (file Ignore)
	SetAside int `json:"setAside,omitempty"` // set aside into UPDATE
	Skipped  int `json:"skipped,omitempty"`  // its own records were all in OPERA Cloud before this post
	Waiting  int `json:"waiting,omitempty"`  // an own record waits or its answer was lost (file Pending)
}

// mainFile is a file's kind and the store keys of its own records (none for a restriction file
// or a file that could not be read).
type mainFile struct {
	kind string
	keys []ownKey
}

// mainRecords gives each file of the run its kind and own records; the older versions of a
// record (superseded) share its keys, so they count like the version posted.
func mainRecords(profiles []profileSource, reservations []reservationSource, blocks []blockSource, stays []staySource, rates []rateSource, pkgs []packageSource) map[string]*mainFile {
	m := map[string]*mainFile{}
	add := func(file, kind string, k ownKey) {
		f := m[file]
		if f == nil {
			f = &mainFile{kind: kind}
			m[file] = f
		}
		f.keys = append(f.keys, k)
	}
	for _, p := range profiles {
		if !p.embedded {
			add(p.file, store.EntityProfile, ownKey{store.EntityProfile, p.v5})
		}
	}
	for _, r := range reservations {
		k := ownKey{store.EntityReservation, strings.TrimSpace(r.res.ReservationID)}
		for _, f := range append([]string{r.file}, r.superseded...) {
			add(f, store.EntityReservation, k)
		}
	}
	for _, b := range blocks {
		add(b.file, store.EntityBlock, ownKey{store.EntityBlock, b.code})
	}
	for _, s := range stays {
		add(s.file, store.EntityStay, ownKey{store.EntityStay, s.id})
	}
	for _, r := range rates {
		for _, f := range append([]string{r.file}, r.superseded...) {
			add(f, store.EntityRate, ownKey{store.EntityRate, r.code})
		}
	}
	for _, p := range pkgs {
		for _, f := range append([]string{p.file}, p.superseded...) {
			add(f, store.EntityPackage, ownKey{store.EntityPackage, p.code})
		}
	}
	return m
}

// doneBefore lists the own records whose create was done before the post, so the count can tell
// a record created now from one already in OPERA Cloud.
func doneBefore(ctx context.Context, st *store.Store, recs map[string]*mainFile) map[ownKey]bool {
	before := map[ownKey]bool{}
	for _, f := range recs {
		for _, k := range f.keys {
			if _, seen := before[k]; seen || k.id == "" {
				continue
			}
			j, ok, err := st.Get(ctx, k.entity, k.id, store.StepCreate)
			before[k] = err == nil && ok && j.Status == store.Done
		}
	}
	return before
}

// kindOfName guesses the kind of a file the run read no record from (a restriction file, one
// that could not be read) from the OXI file name: <hotel>.<kind>.<id>.xml.
func kindOfName(file string) string {
	name := strings.ToLower(filepath.Base(file))
	for _, k := range []struct{ part, kind string }{
		{".reservation.", store.EntityReservation}, {".profile.", store.EntityProfile}, {".allotment.", store.EntityBlock},
		{".ravr.", store.EntityRestriction}, {".rate.", store.EntityRate}, {".package", store.EntityPackage}, {".stay", store.EntityStay},
	} {
		if strings.Contains(name, k.part) {
			return k.kind
		}
	}
	return "other"
}

// fileKindCounts counts the run's files per kind from their final outcome (files.json) and the
// job store. A file not sent (NotSent) is not processed and not counted, so the total is the
// files the sort moves into a folder.
func fileKindCounts(ctx context.Context, st *store.Store, files map[string]string, recs map[string]*mainFile, before map[ownKey]bool) (map[string]*FileKindCounts, int) {
	out := map[string]*FileKindCounts{}
	processed := 0
	for file, o := range files {
		if o == FileNotSent || o == "" {
			continue
		}
		processed++
		kind := kindOfName(file)
		var keys []ownKey
		if f := recs[file]; f != nil {
			kind, keys = f.kind, f.keys
		}
		c := out[kind]
		if c == nil {
			c = &FileKindCounts{}
			out[kind] = c
		}
		switch {
		case o == FileUpdate:
			c.SetAside++
		case o == FileIgnore:
			c.Ignored++
		case len(keys) > 0 && allCreated(ctx, st, keys):
			if createdNow(keys, before) {
				c.Created++
			} else {
				c.Skipped++
			}
		case o == FileFailed:
			c.Failed++
		case o == FilePending:
			c.Waiting++
		default: // Success without own records in the store (a restriction file)
			c.Created++
		}
	}
	return out, processed
}

func allCreated(ctx context.Context, st *store.Store, keys []ownKey) bool {
	for _, k := range keys {
		j, ok, err := st.Get(ctx, k.entity, k.id, store.StepCreate)
		if err != nil || !ok || j.Status != store.Done {
			return false
		}
	}
	return true
}

func createdNow(keys []ownKey, before map[ownKey]bool) bool {
	for _, k := range keys {
		if !before[k] {
			return true
		}
	}
	return false
}

// filesToTake is the number of files a post processes, for the progress bar: the run's files
// less those set aside, at most the limit (the older versions a limited post also sorts can take
// the count past it; the screen stops at the total).
func filesToTake(files []string, changed int, limit int) int {
	n := len(files) - changed
	if limit > 0 && limit < n {
		n = limit
	}
	if n < 0 {
		return 0
	}
	return n
}
