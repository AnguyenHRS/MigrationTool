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
// later batch with the setting on; the whole file goes, new records in it too. When the export's
// OXI label and the store's are both known and differ (phase 59b, L1), the label decides instead:
// only an export newer than the version in OPERA Cloud is set aside; an older one stays in the
// run, which sends it to Ignore (dropOlder). With the same label as an update already sent it is
// that version, not a change; with the create's label (a file edited in place) the hash decides.
//
// Not counted: a profile inside a reservation file (never updated, decisions.md 2026-10-10),
// and a reservation cancelled in V5 while cancellationSync is on (the cancel step takes it, as
// before). An older message of a record set aside is not in the map: it is in older, with its
// superseded warning, and leaves the run too, to Ignore (profiles and blocks phase 59a,
// reservations, rates and packages 59i; user 2026-12-06); left in the run, it would be the only
// version and be posted. A file that also holds a record kept in the run (a share message whose
// sharer is posted from it) is no older message: it goes to UPDATE with the newest, as before.
// A nil store gives none.
func ChangedFiles(ctx context.Context, st *store.Store, files []string, ropt transform.ReservationOptions) (changed map[string]string, older []Issue) {
	return changedFiles(ctx, st, files, ropt, false)
}

// ChangedFilesStamped is ChangedFiles for a hotel whose profiles carry the V5 ID stamp
// (setting v5IdKeywordType, phase 48): a changed profile is always updated, so profile files
// are not set aside; reservations, rate plans, blocks and packages are as ChangedFiles.
func ChangedFilesStamped(ctx context.Context, st *store.Store, files []string, ropt transform.ReservationOptions, stamped bool) (changed map[string]string, older []Issue) {
	return changedFiles(ctx, st, files, ropt, stamped)
}

func changedFiles(ctx context.Context, st *store.Store, files []string, ropt transform.ReservationOptions, profilesUpdated bool) (map[string]string, []Issue) {
	out := map[string]string{}
	if st == nil {
		return out, nil
	}
	hashes := &fileHashes{}
	check := func(entity, id, file, label string, oxiLabel int64) bool {
		j, ok, err := st.Get(ctx, entity, id, store.StepCreate)
		if err != nil || !ok || j.Status != store.Done || j.AwaitsVersion() {
			return false
		}
		if stored, err := st.Label(ctx, entity, id); err == nil && stored > 0 && oxiLabel > 0 && oxiLabel != stored {
			if oxiLabel < stored {
				return false
			}
		} else if j.FileHash == hashes.of(file) || sentByUpdate(ctx, st, entity, id, oxiLabel, j) {
			return false
		}
		why := label + " " + id + " (cloud ID " + j.DstID + ")"
		if _, seen := out[file]; !seen {
			out[file] = why
		}
		return true
	}
	profiles, reservations, blocks, stays, rates, problems := collectSources(ctx, files, ropt)
	pkgs, pkgProblems := collectPackages(ctx, files)
	problems = append(problems, pkgProblems...)
	kept := keptFiles(profiles, reservations, blocks, stays, rates, pkgs)
	ignored := map[string]bool{} // older messages of a record set aside: to Ignore
	// older sends the older messages of a record set aside to Ignore; a file that holds a record
	// kept in the run goes to UPDATE with the newest instead (it leaves the run whole).
	older := func(superseded []string, why string) {
		for _, f := range superseded {
			if !kept[f] {
				ignored[f] = true
			} else if _, seen := out[f]; !seen {
				out[f] = why
			}
		}
	}
	for _, p := range profiles {
		if !p.embedded && !profilesUpdated && check(store.EntityProfile, p.v5, p.file, "profile", p.profile.Label) {
			older(p.superseded, out[p.file])
		}
	}
	for _, r := range reservations {
		if ropt.CancellationSync && transform.Cancelled(r.res) {
			continue
		}
		rid := strings.TrimSpace(r.res.ReservationID)
		if cl, err := olderThanCancel(ctx, st, rid, r.res.Label); err == nil && cl > 0 {
			continue // older than its cancellation in OPERA Cloud: stays in the run, for Ignore (59f)
		}
		if check(store.EntityReservation, rid, r.file, "reservation", r.res.Label) {
			older(r.superseded, out[r.file])
		}
	}
	for _, r := range rates {
		if check(store.EntityRate, r.code, r.file, "rate plan", r.rate.Label) {
			older(r.superseded, out[r.file])
		}
	}
	for _, b := range blocks {
		if check(store.EntityBlock, b.code, b.file, "block", b.block.Label) {
			older(b.superseded, out[b.file])
		}
	}
	for _, p := range pkgs {
		if check(store.EntityPackage, p.code, p.file, "package", p.pkg.Label) {
			older(p.superseded, out[p.file])
		}
	}
	// Only their superseded warnings: a share message's own problems are not the reason.
	var olderIssues []Issue
	for _, i := range problems {
		if ignored[i.File] && isOlderMessage(i) {
			olderIssues = append(olderIssues, i)
		}
	}
	return out, olderIssues
}

// sentByUpdate: the export with this OXI label was sent by an update (done), after the create
// (phase 59b, L1); its file is no change any more. The update seeded with the create carries the
// create's label, so a file edited in place without a new label is still compared by its hash.
func sentByUpdate(ctx context.Context, st *store.Store, entity, id string, label int64, created store.Job) bool {
	if label <= 0 || label <= created.Label {
		return false
	}
	u, ok, err := st.Get(ctx, entity, id, store.StepUpdate)
	return err == nil && ok && u.Status == store.Done && u.Label == label
}

// ChangedProblem is the warning of a file set aside by ChangedFiles.
func ChangedProblem(why string) string {
	return why + " is in OPERA Cloud already and its export changed: not validated or posted, moved to UPDATE (Update changed records = No); post it in a later batch with Update changed records = Yes"
}

// withoutChanged splits the files of a post (Update changed records = No): the changed ones are
// set aside as Update with a warning, the older messages of a profile or block set aside leave
// the run for Ignore (older, their warnings), the rest is posted.
func withoutChanged(ctx context.Context, opt PostOptions, files []string) ([]string, map[string]string, []Issue) {
	if opt.UpdateChanged {
		return files, nil, nil
	}
	changed, older := ChangedFilesStamped(ctx, opt.Store, files, opt.Reservation, opt.StampType != "")
	if len(changed) == 0 {
		return files, nil, nil
	}
	return notIn(notIn(files, changed), issueFiles(older)), changed, older
}

// issueFiles is the set of the files of is, for notIn.
func issueFiles(is []Issue) map[string]string {
	out := make(map[string]string, len(is))
	for _, i := range is {
		out[i.File] = ""
	}
	return out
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
