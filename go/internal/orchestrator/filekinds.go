package orchestrator

import (
	"path/filepath"
	"strings"

	"oxi2ohip/internal/store"
)

// Phase 39c (user, 2026-11-26): a post's result in files. Each file counts once, under the kind
// of its own record (a reservation file under reservation; the guest profile inside it is not
// counted), so the kinds add up to the files processed. The other steps (shares, fixed charges,
// block links, ...) stay in the counts per kind, the problems and the report.

// FileKindCounts are the files of one kind processed by a post, by the folder the sort moves them
// to (phase 41b, user 2026-11-27: the same numbers as the folders; replaces 39c's created and
// skipped, which left a Pending file under created). Fields are in sorted key order.
type FileKindCounts struct {
	Failed  int `json:"failed,omitempty"`  // Failed and Failed_update
	Pending int `json:"pending,omitempty"` // Pending, UPDATE and Ignore
	Success int `json:"success,omitempty"`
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
			for _, f := range append([]string{p.file}, p.superseded...) {
				add(f, store.EntityProfile, ownKey{store.EntityProfile, p.v5})
			}
		}
	}
	for _, r := range reservations {
		k := ownKey{store.EntityReservation, strings.TrimSpace(r.res.ReservationID)}
		for _, f := range append([]string{r.file}, r.superseded...) {
			add(f, store.EntityReservation, k)
		}
	}
	for _, b := range blocks {
		for _, f := range append([]string{b.file}, b.superseded...) {
			add(f, store.EntityBlock, ownKey{store.EntityBlock, b.code})
		}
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

// fileKindCounts counts the run's files per kind by their final outcome (files.json), grouped as
// FolderGroup does. A file not sent (NotSent) is not processed and not counted, so the total is
// the files the sort moves into a folder.
func fileKindCounts(files map[string]string, recs map[string]*mainFile) (map[string]*FileKindCounts, int) {
	out := map[string]*FileKindCounts{}
	processed := 0
	for file, o := range files {
		g := FolderGroup(o)
		if g == "" {
			continue
		}
		processed++
		kind := kindOfName(file)
		if f := recs[file]; f != nil {
			kind = f.kind
		}
		c := out[kind]
		if c == nil {
			c = &FileKindCounts{}
			out[kind] = c
		}
		switch g {
		case FileSuccess:
			c.Success++
		case FileFailed:
			c.Failed++
		default:
			c.Pending++
		}
	}
	return out, processed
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
