package orchestrator

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// latestReservations keeps one message per V5 reservation (phase 18e). An export can hold the
// whole history of a reservation (RESERVED on day N, an edit later, INHOUSE at check-in), so the
// newest full message is posted: highest OXI label, then file name. A share action message
// (mfReservationAction SHARE) holds only the share link, without rate plans, and is never
// posted while a full message exists. The others are reported and listed as superseded; their
// files go to Ignore (phase 59i, as profiles and blocks in 59a). A cancelled message is not
// part of the choice: with its reserved message it stays a pair (the reserved one creates, the
// cancelled one cancels; decisions.md 2026-10-24).
func latestReservations(srcs []reservationSource) ([]reservationSource, []Issue) {
	byID := map[string][]int{}
	var ids []string
	for i, s := range srcs {
		rid := strings.TrimSpace(s.res.ReservationID)
		if rid == "" || transform.Cancelled(s.res) {
			ids = append(ids, "\x00"+strconv.Itoa(i)) // no ID: kept, reported by the transform
			byID[ids[len(ids)-1]] = []int{i}
			continue
		}
		if _, ok := byID[rid]; !ok {
			ids = append(ids, rid)
		}
		byID[rid] = append(byID[rid], i)
	}
	newer := func(a, b reservationSource) bool { // a is newer than b
		return newerVersion(a.res.Label, a.file, b.res.Label, b.file)
	}
	var out []reservationSource
	var issues []Issue
	for _, id := range ids {
		idx := byID[id]
		best := -1
		for _, i := range idx {
			if shareAction(srcs[i]) {
				continue
			}
			if best < 0 || newer(srcs[i], srcs[best]) {
				best = i
			}
		}
		if best < 0 { // only share action messages: the newest, reported by the transform
			for _, i := range idx {
				if best < 0 || newer(srcs[i], srcs[best]) {
					best = i
				}
			}
		}
		kept := srcs[best]
		var older []int
		for _, i := range idx {
			if i != best {
				older = append(older, i)
			}
		}
		sort.Slice(older, func(a, b int) bool { return newer(srcs[older[a]], srcs[older[b]]) }) // newest first
		for _, i := range older {
			s := srcs[i]
			what := "older message"
			if shareAction(s) {
				what = "share action message (share link only)"
			}
			kept.superseded = append(kept.superseded, s.file)
			issues = append(issues, Issue{
				Entity: store.EntityReservation, File: s.file, SrcID: strings.TrimSpace(s.res.ReservationID), Severity: transform.SeverityWarning,
				Problem: olderMessageProblem(what, "reservation", s.res.Label, kept.file, kept.res.Label),
			})
		}
		out = append(out, kept)
	}
	return out, issues
}

// supersededMark is in the problem of every superseded message of a reservation (IsSuperseded);
// legacyMark in the text before phase 59i, still in the problems.json of earlier runs.
const (
	supersededMark = " of the reservation" + newestMark
	legacyMark     = " of the reservation; not posted, "
)

// IsSuperseded tells whether an issue reports an older message of a reservation whose newest
// message is posted instead (phase 18e); Step 6 Verify lists those apart (phase 20h).
func IsSuperseded(i Issue) bool {
	return i.Entity == store.EntityReservation && i.Severity == transform.SeverityWarning &&
		(strings.Contains(i.Problem, supersededMark) || strings.Contains(i.Problem, legacyMark))
}

// ReservationFile is one parsed reservation message of an export. Superseded
// (SelectReservations) lists the files of older messages of the same reservation.
type ReservationFile struct {
	Path        string
	Reservation *oxi.Reservation
	Superseded  []string
}

// SelectReservations picks the reservations of an export the way post and dry run do, for
// validate: the newest full message per V5 reservation (phase 18e). ownPMSID is the setting
// sharerOwnPMSID (phase 35e). Older lists the files of the older messages that go to Ignore
// (phase 59i): every superseded file in which no kept reservation lives (a share message whose
// sharer is posted from it keeps that sharer's outcome).
func SelectReservations(in []ReservationFile, ownPMSID bool) (kept []ReservationFile, issues []Issue, older []string) {
	srcs := make([]reservationSource, len(in))
	for i, f := range in {
		srcs[i] = reservationSource{file: f.Path, res: f.Reservation}
	}
	ks, issues := prepareReservations(srcs, ownPMSID)
	kept = make([]ReservationFile, len(ks))
	files := map[string]bool{}
	for i, s := range ks {
		kept[i] = ReservationFile{Path: s.file, Reservation: s.res, Superseded: s.superseded}
		files[s.file] = true
	}
	seen := map[string]bool{}
	for _, s := range ks {
		for _, f := range s.superseded {
			if !files[f] && !seen[f] {
				seen[f] = true
				older = append(older, f)
			}
		}
	}
	return kept, issues, older
}

// prepareReservations splits in-house share messages into their legs (phase 18f), then keeps
// the newest message of each reservation (18e): a sharer copied from a newer message wins over
// the sharer's own older file. With ownPMSID (setting sharerOwnPMSID, phase 35e) an embedded
// sharer carrying the main leg's PMSID gets its own ID, said once for the run.
func prepareReservations(srcs []reservationSource, ownPMSID bool) ([]reservationSource, []Issue) {
	var all []reservationSource
	var issues []Issue
	for _, s := range srcs {
		host, sharers, ps, fixed := transform.EmbeddedSharers(s.res, ownPMSID)
		for _, p := range ps {
			issues = append(issues, Issue{Code: p.Code, Entity: store.EntityReservation, Field: p.Field, File: s.file,
				Problem: p.Problem, Severity: p.Severity, SrcID: strings.TrimSpace(s.res.ReservationID)})
		}
		hs := reservationSource{file: s.file, res: host}
		for _, sh := range sharers {
			hs.sharers = append(hs.sharers, strings.TrimSpace(sh.ReservationID))
		}
		all = append(all, hs)
		for _, sh := range sharers {
			id := strings.TrimSpace(sh.ReservationID)
			others := slices.DeleteFunc(slices.Clone(hs.sharers), func(o string) bool { return o == id })
			all = append(all, reservationSource{file: s.file, res: sh, embeddedIn: strings.TrimSpace(s.res.ReservationID),
				pmsidFixed: slices.Contains(fixed, id), coSharers: others})
		}
	}
	kept, older := latestReservations(all)
	// One line for the run, not one per sharer (phase 35d: PDXSIN has thousands), counting only
	// the sharers kept: one superseded by a newer message of its own is not posted from here.
	n := 0
	for _, k := range kept {
		if k.pmsidFixed {
			n++
		}
	}
	if n > 0 {
		issues = append(issues, Issue{Entity: store.EntityReservation, Field: "ReservationReferences", Severity: transform.SeverityWarning,
			Problem: PMSIDSharersProblem(n)})
	}
	return kept, append(issues, older...)
}

// PMSIDSharersProblem is the run's one warning for the embedded sharers whose PMSID was the
// main leg's (phase 35d, decisions.md 2026-11-24).
func PMSIDSharersProblem(n int) string {
	noun := "sharers carry"
	if n == 1 {
		noun = "sharer carries"
	}
	return fmt.Sprintf("%d %s their main leg's PMSID in the export: each is sent with its own reservation ID as PMSID", n, noun)
}

func shareAction(s reservationSource) bool {
	return strings.EqualFold(strings.TrimSpace(s.res.ReservationAction), "SHARE")
}
