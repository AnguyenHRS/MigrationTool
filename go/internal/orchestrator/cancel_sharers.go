package orchestrator

import (
	"context"
	"sort"
	"strings"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 58b (decisions.md 2026-12-05): V5 cancels a main guest with one CANCEL message that
// holds only the main guest, while its sharers came embedded in its earlier message and were
// joined to it by the share step. OPERA Cloud neither cascades the cancel nor breaks the share
// (UAT HRSSG 2026-12-05), so the sharers would stay Reserved with no V5 reservation behind them.
// The cancel post-phase therefore cancels them too, unless V5 still holds them in this run.

// sharerCancel is an embedded sharer of a cancelled main guest, to cancel with it.
type sharerCancel struct {
	rid     string // the sharer's V5 ID
	cloudID string // its own cloud reservation (its create job's DstID)
	main    string // the main guest's V5 ID
}

// sharerScope is what the run holds of the reservations a sharer cancel must leave alone.
type sharerScope struct {
	// live: V5 ID -> the embeddedIn of each live (not cancelled) message of it in the run ("" for
	// its own message). A sharer embedded only in the cancelled main guest's own older message is
	// not held: that message is replaced by the cancel.
	live map[string][]string
	// ownCancel: V5 IDs with a cancel message of their own in the run; their own cancel takes them.
	ownCancel map[string]bool
}

// newSharerScope reads the scope from the run's reservations (embedded sharers included) and
// from those of the files set aside as changed, which V5 still holds too.
func newSharerScope(srcs ...[]reservationSource) sharerScope {
	sc := sharerScope{live: map[string][]string{}, ownCancel: map[string]bool{}}
	for _, list := range srcs {
		for _, s := range list {
			rid := strings.TrimSpace(s.res.ReservationID)
			switch {
			case rid == "":
			case transform.Cancelled(s.res):
				sc.ownCancel[rid] = true
			default:
				sc.live[rid] = append(sc.live[rid], s.embeddedIn)
			}
		}
	}
	return sc
}

// held reports whether the run still holds sharer as a live message, its own or embedded in a
// message other than the main guest's.
func (sc sharerScope) held(sharer, main string) bool {
	for _, in := range sc.live[sharer] {
		if in != main {
			return true
		}
	}
	return false
}

// hasCancelled: the run holds a reservation cancelled in V5 (only then is the scope read).
func hasCancelled(srcs []reservationSource) bool {
	for _, s := range srcs {
		if transform.Cancelled(s.res) {
			return true
		}
	}
	return false
}

// asideSources are the reservations of the files set aside as changed (Update changed records =
// No): V5 still holds them, so their sharers are kept.
func asideSources(ctx context.Context, changed map[string]string, ropt transform.ReservationOptions) []reservationSource {
	if len(changed) == 0 {
		return nil
	}
	files := make([]string, 0, len(changed))
	for f := range changed {
		files = append(files, f)
	}
	sort.Strings(files)
	_, res, _, _, _, _ := collectSources(ctx, files, ropt)
	return res
}

// embeddedSharers finds the sharers to cancel with the main guest main: the legs joined to its
// cloud reservation (done combineShare jobs, not broken since) that were embedded in one of its
// messages, which the run does not hold and whose own cancel is not in the run. A leg of a
// share in files of their own is never one: V5 sends its own cancel.
func embeddedSharers(ctx context.Context, st *store.Store, main string, sc sharerScope) ([]sharerCancel, error) {
	if st == nil || main == "" {
		return nil, nil
	}
	mc, ok, err := st.Get(ctx, store.EntityReservation, main, store.StepCreate)
	if err != nil || !ok || mc.Status != store.Done || mc.DstID == "" {
		return nil, err
	}
	mainFiles, err := jobFiles(ctx, st, main)
	if err != nil {
		return nil, err
	}
	joins, err := st.JoinedTo(ctx, mc.DstID)
	if err != nil {
		return nil, err
	}
	var out []sharerCancel
	for _, j := range joins {
		s := j.SrcID
		if s == main || sc.held(s, main) || sc.ownCancel[s] {
			continue
		}
		sj, ok, err := st.Get(ctx, store.EntityReservation, s, store.StepCreate)
		if err != nil {
			return nil, err
		}
		if !ok || sj.Status != store.Done || sj.DstID == "" {
			continue
		}
		files, err := jobFiles(ctx, st, s)
		if err != nil {
			return nil, err
		}
		// Embedded: the sharer was created or updated from a message of the main guest (UAT
		// 2026-12-05: 8480581 has the create file of 8480580). A leg with files of its own never
		// shares one with the main guest.
		if shareFile(files, mainFiles) {
			out = append(out, sharerCancel{rid: s, cloudID: sj.DstID, main: main})
		}
	}
	return out, nil
}

// jobFiles are the files of a reservation's create and update jobs.
func jobFiles(ctx context.Context, st *store.Store, rid string) ([]string, error) {
	var out []string
	for _, step := range []string{store.StepCreate, store.StepUpdate} {
		j, ok, err := st.Get(ctx, store.EntityReservation, rid, step)
		if err != nil {
			return nil, err
		}
		if ok && j.File != "" {
			out = append(out, j.File)
		}
	}
	return out, nil
}

func shareFile(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// sharerSource is the source a sharer's cancel runs under: the main guest's cancel file, so its
// outcome and problems go with that file.
func sharerSource(mainSrc reservationSource, s sharerCancel) reservationSource {
	return reservationSource{file: mainSrc.file, res: mainSrc.res, embeddedIn: s.main}
}

// sharerCancellation is the main guest's cancellation as sent for a sharer: its reason and
// description, without its V5 cancellation number (user, 2026-12-05, decision (a)): V5 gave the
// sharer none, and the body without one is the one proven on UAT (run 20261205-172659).
func sharerCancellation(c transform.Cancellation) transform.Cancellation {
	c.Number = ""
	return c
}

// plannedSharer is a sharer cancel of the dry run: the request a live post would send.
type plannedSharer struct {
	sharerCancel
	file string // the main guest's cancel file
	req  Request
}

// sharerCancelPlan lists the sharer cancels a live post would make for the run's cancelled main
// guests (cancel, from splitCancelled), those done already left out. It reads only the job
// store, never OPERA Cloud, so a sharer already cancelled there is still listed (the live post
// reads it first and sends nothing). The live post goes on only when the main guest's cancel is
// done; the dry run assumes it will be.
func sharerCancelPlan(ctx context.Context, cancel []reservationSource, sc sharerScope, opt transform.ReservationOptions, st *store.Store) ([]plannedSharer, error) {
	var out []plannedSharer
	seen := map[string]bool{}
	for _, m := range cancel {
		c, ps, ok := transform.Cancel(m.res, opt)
		if !ok || transform.HasErrors(ps) {
			continue
		}
		rid := strings.TrimSpace(m.res.ReservationID)
		sharers, err := embeddedSharers(ctx, st, rid, sc)
		if err != nil {
			return nil, err
		}
		for _, s := range sharers {
			if seen[s.rid] {
				continue
			}
			seen[s.rid] = true
			if done, err := isStepDone(ctx, st, s.rid, store.StepCancel); err != nil || done {
				if err != nil {
					return nil, err
				}
				continue
			}
			out = append(out, plannedSharer{sharerCancel: s, file: m.file, req: Request{
				Entity: store.EntityReservation, SrcID: s.rid, File: m.file,
				Operation: "postCancelReservation", Method: "POST",
				Path: "/rsv/v1/hotels/" + opt.HotelID + "/reservations/" + s.cloudID + "/cancellations",
				Body: transform.CancelBody(opt.HotelID, s.cloudID, sharerCancellation(c)),
			}})
		}
	}
	return out, nil
}
