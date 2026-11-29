package orchestrator

import (
	"context"
	"sort"
	"strings"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ChangedFiles (phase 19, Update changed records = No): the files that hold a record already
// in OPERA Cloud whose export changed since its create (another file hash), each with the
// record it names. They are set aside into UPDATE without a transform or a validation, for a
// later batch with the setting on; the whole file goes, new records in it too.
//
// Not counted: a profile inside a reservation file (never updated, decisions.md 2026-10-10),
// and a reservation cancelled in V5 while cancellationSync is on (the cancel step takes it, as
// before). A superseded version follows its newest. A nil store gives none.
func ChangedFiles(ctx context.Context, st *store.Store, files []string, ropt transform.ReservationOptions) map[string]string {
	return changedFiles(ctx, st, files, ropt, false)
}

// ChangedFilesStamped is ChangedFiles for a hotel whose profiles carry the V5 ID stamp
// (setting v5IdKeywordType, phase 48): a changed profile is always updated, so profile files
// are not set aside; reservations, rate plans, blocks and packages are as ChangedFiles.
func ChangedFilesStamped(ctx context.Context, st *store.Store, files []string, ropt transform.ReservationOptions, stamped bool) map[string]string {
	return changedFiles(ctx, st, files, ropt, stamped)
}

func changedFiles(ctx context.Context, st *store.Store, files []string, ropt transform.ReservationOptions, profilesUpdated bool) map[string]string {
	out := map[string]string{}
	if st == nil {
		return out
	}
	hashes := &fileHashes{}
	check := func(entity, id, file, label string, superseded []string) {
		j, ok, err := st.Get(ctx, entity, id, store.StepCreate)
		if err != nil || !ok || j.Status != store.Done || j.AwaitsVersion() || j.FileHash == hashes.of(file) {
			return
		}
		why := label + " " + id + " (cloud ID " + j.DstID + ")"
		if _, seen := out[file]; !seen {
			out[file] = why
		}
		for _, s := range superseded {
			if _, seen := out[s]; !seen {
				out[s] = why
			}
		}
	}
	profiles, reservations, blocks, _, rates, _ := collectSources(ctx, files, ropt)
	for _, p := range profiles {
		if !p.embedded && !profilesUpdated {
			check(store.EntityProfile, p.v5, p.file, "profile", nil)
		}
	}
	for _, r := range reservations {
		if ropt.CancellationSync && transform.Cancelled(r.res) {
			continue
		}
		check(store.EntityReservation, strings.TrimSpace(r.res.ReservationID), r.file, "reservation", r.superseded)
	}
	for _, r := range rates {
		check(store.EntityRate, r.code, r.file, "rate plan", r.superseded)
	}
	for _, b := range blocks {
		check(store.EntityBlock, b.code, b.file, "block", nil)
	}
	pkgs, _ := collectPackages(ctx, files)
	for _, p := range pkgs {
		check(store.EntityPackage, p.code, p.file, "package", p.superseded)
	}
	return out
}

// ChangedProblem is the warning of a file set aside by ChangedFiles.
func ChangedProblem(why string) string {
	return why + " is in OPERA Cloud already and its export changed: not validated or posted, moved to UPDATE (Update changed records = No); post it in a later batch with Update changed records = Yes"
}

// withoutChanged splits the files of a post (Update changed records = No): the changed ones are
// set aside as Update with a warning, the rest is posted.
func withoutChanged(ctx context.Context, opt PostOptions, files []string) ([]string, map[string]string) {
	if opt.UpdateChanged {
		return files, nil
	}
	changed := ChangedFilesStamped(ctx, opt.Store, files, opt.Reservation, opt.StampType != "")
	if len(changed) == 0 {
		return files, nil
	}
	return notIn(files, changed), changed
}

// notIn is files without those set aside.
func notIn(files []string, aside map[string]string) []string {
	rest := make([]string, 0, len(files))
	for _, f := range files {
		if _, ok := aside[f]; !ok {
			rest = append(rest, f)
		}
	}
	return rest
}

// changedIssues are the warnings of the files set aside, in file order.
func changedIssues(changed map[string]string) []Issue {
	files := make([]string, 0, len(changed))
	for f := range changed {
		files = append(files, f)
	}
	sort.Strings(files)
	out := make([]Issue, 0, len(files))
	for _, f := range files {
		out = append(out, Issue{File: f, Severity: transform.SeverityWarning, Problem: ChangedProblem(changed[f])})
	}
	return out
}
