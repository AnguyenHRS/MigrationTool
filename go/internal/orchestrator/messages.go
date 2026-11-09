package orchestrator

import (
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
// posted while a full message exists. The others are reported and listed as superseded; they
// share the outcome of the message that is posted, as for rates. A cancelled message is not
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
		if a.res.Label != b.res.Label {
			return a.res.Label > b.res.Label
		}
		return a.file > b.file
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
				Problem: what + " (OXI label " + strconv.FormatInt(s.res.Label, 10) + ")" + supersededMark +
					kept.file + " (label " + strconv.FormatInt(kept.res.Label, 10) + ") is",
			})
		}
		out = append(out, kept)
	}
	return out, issues
}

// supersededMark is in the problem of every superseded message (IsSuperseded).
const supersededMark = " of the reservation; not posted, "

// IsSuperseded tells whether an issue reports an older message of a reservation whose newest
// message is posted instead (phase 18e); Step 6 Verify lists those apart (phase 20h).
func IsSuperseded(i Issue) bool {
	return i.Entity == store.EntityReservation && i.Severity == transform.SeverityWarning && strings.Contains(i.Problem, supersededMark)
}

// ReservationFile is one parsed reservation message of an export.
type ReservationFile struct {
	Path        string
	Reservation *oxi.Reservation
}

// SelectReservations picks the reservations of an export the way post and dry run do, for
// validate: the newest full message per V5 reservation (phase 18e).
func SelectReservations(in []ReservationFile) ([]ReservationFile, []Issue) {
	srcs := make([]reservationSource, len(in))
	for i, f := range in {
		srcs[i] = reservationSource{file: f.Path, res: f.Reservation}
	}
	kept, issues := prepareReservations(srcs)
	out := make([]ReservationFile, len(kept))
	for i, s := range kept {
		out[i] = ReservationFile{Path: s.file, Reservation: s.res}
	}
	return out, issues
}

// prepareReservations splits in-house share messages into their legs (phase 18f), then keeps
// the newest message of each reservation (18e): a sharer copied from a newer message wins over
// the sharer's own older file.
func prepareReservations(srcs []reservationSource) ([]reservationSource, []Issue) {
	var all []reservationSource
	var issues []Issue
	for _, s := range srcs {
		host, sharers, ps := transform.EmbeddedSharers(s.res)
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
			all = append(all, reservationSource{file: s.file, res: sh, embeddedIn: strings.TrimSpace(s.res.ReservationID)})
		}
	}
	kept, older := latestReservations(all)
	return kept, append(issues, older...)
}

func shareAction(s reservationSource) bool {
	return strings.EqualFold(strings.TrimSpace(s.res.ReservationAction), "SHARE")
}
