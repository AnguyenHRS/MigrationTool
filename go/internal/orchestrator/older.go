package orchestrator

import (
	"context"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 59b (docs/update-consistency-review.md U1, L1; decisions.md 2026-12-06): an export older
// than the version in OPERA Cloud is never sent over it. The job store keeps the OXI label of
// each create and update (store.Label); a record of the run whose export has a lower label leaves
// the run before anything is read or sent, like an older message of 59a, and its file goes to
// Ignore with a warning. A file in UPDATE or Failed posted after a newer batch is the case: its
// hash differs from the cloud version, so hashes alone would send it.

// olderMark is in the problem of every export older than the version in OPERA Cloud.
const olderMark = " is older than the version in OPERA Cloud ("

// olderProblem is the warning on an export older than the version in OPERA Cloud.
func olderProblem(what string, label, stored int64, dstID string) string {
	cloud := "OXI label " + strconv.FormatInt(stored, 10)
	if dstID != "" {
		cloud += ", cloud ID " + dstID
	}
	return "export of the " + what + " (OXI label " + strconv.FormatInt(label, 10) + ")" + olderMark + cloud + "): not sent (Ignore)"
}

// olderThanCloud compares an export's OXI label with the newest one the store sent for the
// record. Older only when both are known and the export's is lower: a label 0 on either side
// (a store from before 59b, a file without a label) or an equal label leaves the choice to the
// hashes, as before. A nil store knows no label.
func olderThanCloud(ctx context.Context, st *store.Store, entity, srcID string, label int64) (stored int64, older bool, err error) {
	if st == nil || label <= 0 || srcID == "" {
		return 0, false, nil
	}
	stored, err = st.Label(ctx, entity, srcID)
	if err != nil || stored <= 0 {
		return stored, false, err
	}
	return stored, label < stored, nil
}

// olderThanCancel is the label of the cancellation the cancel step sent for a reservation when an
// active export with this label is older than it (phase 59f), else 0. Unknown labels compare as
// before 59f: not older.
func olderThanCancel(ctx context.Context, st *store.Store, rid string, label int64) (int64, error) {
	if st == nil || label <= 0 || rid == "" {
		return 0, nil
	}
	cl, err := st.CancelLabel(ctx, store.EntityReservation, rid)
	if err != nil || cl <= label {
		return 0, err
	}
	return cl, nil
}

// olderThanCancelProblem is the warning on an active reservation export older than the
// cancellation in OPERA Cloud (phase 59f); it holds olderMark, as every export left out as older.
func olderThanCancelProblem(label, cancelLabel int64, dstID string) string {
	cloud := "its cancellation, OXI label " + strconv.FormatInt(cancelLabel, 10)
	if dstID != "" {
		cloud += ", cloud ID " + dstID
	}
	return "export of the reservation (OXI label " + strconv.FormatInt(label, 10) + ")" + olderMark + cloud + "): not sent (Ignore)"
}

// olderCancelProblem is the warning on a cancelled message older than the active version in OPERA
// Cloud (phase 59f): V5 reinstated the reservation after this cancellation.
func olderCancelProblem(label, stored int64, dstID string) string {
	cloud := "OXI label " + strconv.FormatInt(stored, 10)
	if dstID != "" {
		cloud += ", cloud ID " + dstID
	}
	return "cancellation (OXI label " + strconv.FormatInt(label, 10) + ")" + olderMark + cloud + ", active again in V5): not cancelled (Ignore)"
}

// olderRun is what dropOlder took out of a run: the files that go to Ignore, the warnings, and
// the sources (the RawFile rows record them; the sharer scope of 58b still counts the
// reservations, which V5 holds in a newer version).
type olderRun struct {
	// ignore: the files of the older exports and their own older messages of the run, unless a
	// record kept in the run lives in the file (a share message holding another guest).
	ignore       map[string]bool
	issues       []Issue
	profiles     []profileSource
	reservations []reservationSource
	blocks       []blockSource
	stays        []staySource
	rates        []rateSource
	pkgs         []packageSource
	// superseded counts the messages left out per entity: each older export and its own older
	// messages of the run.
	superseded map[string]int
}

// dropOlder takes out of the run the records whose export is older than the version in OPERA
// Cloud: a profile file (not a copy inside another file), a reservation, a block, a rate or a
// package. Its whole file leaves, like a file set aside as changed (the copies of profiles inside
// it too), with its own older messages of the run; none is transformed, validated or sent, and no
// later step runs for it (routing, fixed charges, block link, grid, schedules, profile steps).
// A sharer built from a newer share message whose own version in OPERA Cloud is newer still is
// left out alone: its main guest's file stays. Phase 59f (decisions.md 2026-12-08): an active
// reservation export older than the cancellation the cancel step sent is older too, and a
// cancelled message older than the active version in OPERA Cloud (V5 reinstated the reservation
// after it) is not cancelled; both go to Ignore.
func dropOlder(ctx context.Context, st *store.Store, profiles *[]profileSource, reservations *[]reservationSource, blocks *[]blockSource, stays *[]staySource, rates *[]rateSource, pkgs *[]packageSource) (olderRun, error) {
	o := olderRun{ignore: map[string]bool{}, superseded: map[string]int{}}
	if st == nil {
		return o, nil
	}
	files := map[string]bool{}  // files that leave the run
	others := map[string]bool{} // their own older messages of the run, and the files of older sharers
	// check reports the record when its export is older.
	check := func(entity, what, id, file string, label int64, superseded []string) (bool, error) {
		stored, older, err := olderThanCloud(ctx, st, entity, id, label)
		if err != nil {
			return false, err
		}
		problem := func(dst string) string { return olderProblem(what, label, stored, dst) }
		if !older && entity == store.EntityReservation {
			// An active export older than the cancellation in OPERA Cloud (phase 59f).
			cl, err := olderThanCancel(ctx, st, id, label)
			if err != nil || cl == 0 {
				return false, err
			}
			problem = func(dst string) string { return olderThanCancelProblem(label, cl, dst) }
		} else if !older {
			return false, nil
		}
		dst, _, err := st.DstID(ctx, entity, id)
		if err != nil {
			return false, err
		}
		o.issues = append(o.issues, Issue{Entity: entity, SrcID: id, File: file, Severity: transform.SeverityWarning,
			Problem: problem(dst)})
		o.superseded[entity] += 1 + len(superseded)
		for _, f := range superseded {
			others[f] = true
		}
		return true, nil
	}
	whole := func(entity, what, id, file string, label int64, superseded []string) error {
		older, err := check(entity, what, id, file, label, superseded)
		if older {
			files[file] = true
		}
		return err
	}
	for _, p := range *profiles {
		if !p.embedded {
			if err := whole(store.EntityProfile, "profile", p.v5, p.file, p.profile.Label, p.superseded); err != nil {
				return o, err
			}
		}
	}
	sharers := map[*oxi.Reservation]bool{} // sharers left out alone
	for _, r := range *reservations {
		rid := strings.TrimSpace(r.res.ReservationID)
		if transform.Cancelled(r.res) {
			// A cancellation older than the active version in OPERA Cloud: V5 reinstated the
			// reservation after it (phase 59f). Its file holds only this cancellation.
			stored, older, err := olderThanCloud(ctx, st, store.EntityReservation, rid, r.res.Label)
			if err != nil {
				return o, err
			}
			if older {
				dst, _, err := st.DstID(ctx, store.EntityReservation, rid)
				if err != nil {
					return o, err
				}
				o.issues = append(o.issues, Issue{Entity: store.EntityReservation, SrcID: rid, File: r.file, Severity: transform.SeverityWarning,
					Field: cancelStatusField, Problem: olderCancelProblem(r.res.Label, stored, dst)})
				o.superseded[store.EntityReservation]++
				files[r.file] = true
			}
			continue
		}
		if r.embeddedIn == "" {
			if err := whole(store.EntityReservation, "reservation", rid, r.file, r.res.Label, r.superseded); err != nil {
				return o, err
			}
			continue
		}
		older, err := check(store.EntityReservation, "reservation", rid, r.file, r.res.Label, r.superseded)
		if err != nil {
			return o, err
		}
		if older {
			sharers[r.res] = true
			others[r.file] = true
		}
	}
	for _, b := range *blocks {
		if err := whole(store.EntityBlock, "block", b.code, b.file, b.block.Label, b.superseded); err != nil {
			return o, err
		}
	}
	for _, r := range *rates {
		if err := whole(store.EntityRate, "rate plan", r.code, r.file, r.rate.Label, r.superseded); err != nil {
			return o, err
		}
	}
	for _, p := range *pkgs {
		if err := whole(store.EntityPackage, "package", p.code, p.file, p.pkg.Label, p.superseded); err != nil {
			return o, err
		}
	}
	if len(o.issues) == 0 {
		return o, nil
	}
	*profiles, o.profiles = split(*profiles, func(p profileSource) bool { return files[p.file] })
	*reservations, o.reservations = split(*reservations, func(r reservationSource) bool { return files[r.file] || sharers[r.res] })
	*blocks, o.blocks = split(*blocks, func(b blockSource) bool { return files[b.file] })
	*stays, o.stays = split(*stays, func(s staySource) bool { return files[s.file] })
	*rates, o.rates = split(*rates, func(r rateSource) bool { return files[r.file] })
	*pkgs, o.pkgs = split(*pkgs, func(p packageSource) bool { return files[p.file] })
	for f := range files {
		o.ignore[f] = true
	}
	// The own older messages of every record that left with a file (a sharer inside an older share
	// message too): no record of the run is left for them to follow.
	for _, r := range o.reservations {
		for _, f := range r.superseded {
			others[f] = true
		}
	}
	for _, p := range o.profiles {
		for _, f := range p.superseded {
			others[f] = true
		}
	}
	// An older message or an older sharer's file goes to Ignore only when no record of the run
	// lives in it: a share message whose main guest is posted follows that guest.
	kept := keptFiles(*profiles, *reservations, *blocks, *stays, *rates, *pkgs)
	for f := range others {
		if !kept[f] {
			o.ignore[f] = true
		}
	}
	return o, nil
}

// keptFiles are the files of the records a run posts.
func keptFiles(profiles []profileSource, reservations []reservationSource, blocks []blockSource, stays []staySource, rates []rateSource, pkgs []packageSource) map[string]bool {
	m := map[string]bool{}
	for _, p := range profiles {
		m[p.file] = true
	}
	for _, r := range reservations {
		m[r.file] = true
	}
	for _, b := range blocks {
		m[b.file] = true
	}
	for _, s := range stays {
		m[s.file] = true
	}
	for _, r := range rates {
		m[r.file] = true
	}
	for _, p := range pkgs {
		m[p.file] = true
	}
	return m
}

// split parts a list into the items kept and those out (out reports true), each in its order.
func split[T any](all []T, out func(T) bool) (kept, left []T) {
	kept = all[:0:0]
	for _, x := range all {
		if out(x) {
			left = append(left, x)
		} else {
			kept = append(kept, x)
		}
	}
	return kept, left
}

// count adds the messages left out to the run's superseded counts, with the older messages of a
// profile or block of the run (59a), which no count had before.
func (o olderRun) count(res *PostResult, profiles []profileSource, blocks []blockSource) {
	res.Profiles.Superseded += o.superseded[store.EntityProfile]
	for _, p := range profiles {
		if !p.embedded {
			res.Profiles.Superseded += len(p.superseded)
		}
	}
	res.Reservations.Superseded += o.superseded[store.EntityReservation]
	nb := o.superseded[store.EntityBlock]
	for _, b := range blocks {
		nb += len(b.superseded)
	}
	if nb > 0 {
		if res.Blocks == nil {
			res.Blocks = &BlockCounts{}
		}
		res.Blocks.Superseded += nb
	}
	if n := o.superseded[store.EntityRate]; n > 0 {
		if res.Rates == nil {
			res.Rates = &RateCounts{}
		}
		res.Rates.Superseded += n
	}
	if n := o.superseded[store.EntityPackage]; n > 0 {
		if res.Packages == nil {
			res.Packages = &PackageCounts{}
		}
		res.Packages.Superseded += n
	}
}

// countPlan is count for a dry run.
func (o olderRun) countPlan(p *Plan, profiles []profileSource, blocks []blockSource) {
	p.Profiles.Superseded += o.superseded[store.EntityProfile]
	for _, s := range profiles {
		if !s.embedded {
			p.Profiles.Superseded += len(s.superseded)
		}
	}
	p.Reservations.Superseded += o.superseded[store.EntityReservation]
	nb := o.superseded[store.EntityBlock]
	for _, b := range blocks {
		nb += len(b.superseded)
	}
	if nb > 0 {
		if p.Blocks == nil {
			p.Blocks = &Counts{}
		}
		p.Blocks.Superseded += nb
	}
	if n := o.superseded[store.EntityRate]; n > 0 {
		if p.Rates == nil {
			p.Rates = &RatePlanCounts{}
		}
		p.Rates.Superseded += n
	}
	if n := o.superseded[store.EntityPackage]; n > 0 {
		if p.Packages == nil {
			p.Packages = &PackagePlanCounts{}
		}
		p.Packages.Superseded += n
	}
}

// OlderThanCloud is dropOlder for Step 2 Check (phase 59b): the warnings of the exports older
// than the version in OPERA Cloud and every file that goes to Ignore with them, so Check
// validates what the post sends and lists the rest under Ignore. A nil store gives none.
func OlderThanCloud(ctx context.Context, st *store.Store, files []string, ropt transform.ReservationOptions) ([]Issue, map[string]bool, error) {
	if st == nil {
		return nil, nil, nil
	}
	profiles, reservations, blocks, stays, rates, _ := collectSources(ctx, files, ropt)
	pkgs, _ := collectPackages(ctx, files)
	o, err := dropOlder(ctx, st, &profiles, &reservations, &blocks, &stays, &rates, &pkgs)
	return o.issues, o.ignore, err
}
