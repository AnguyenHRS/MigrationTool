package orchestrator

import (
	"context"
	"strings"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Operations counts what the optional operations of a live post would touch (phase 20x). The
// dry run counts them whatever their switches are, so Step 5 Post can show a number beside
// each tick box, also for one that is off. Steps already done in the job store are not
// counted. Fields are in sorted key order.
type Operations struct {
	ARAccounts int           `json:"arAccounts"` // profiles with an AR number (setting arAccounts)
	BlockLinks BlockLinkPlan `json:"blockLinks"` // no switch: always done
	Cancels    int           `json:"cancels"`    // reservations cancelled in V5 (setting cancellationSync)
	CheckIns   CheckInPlan   `json:"checkIns"`   // in-house reservations (setting checkIn)
	Reinstates int           `json:"reinstates"` // cancelled by the cancel step, active again in V5 (setting cancellationSync, phase 59f)
	Shares     int           `json:"shares"`     // share pairs (setting combineShares)
}

// BlockLinkPlan: reservations created with their block, and those created without it and
// linked once the block is posted.
type BlockLinkPlan struct {
	AtCreate int `json:"atCreate"`
	Later    int `json:"later"`
}

// CheckInPlan: in-house reservations that arrive on the business date (checked in), and those
// that arrive on another date (left Reserved, reported for the hotel).
type CheckInPlan struct {
	OtherDate int `json:"otherDate"`
	Planned   int `json:"planned"`
}

// countCancels counts the reservations cancelled in V5 that a run with cancellationSync on
// would cancel: one per reservation (splitCancelled), without those whose cancellation has
// errors or is done already, and the embedded sharers cancelled with a main guest (phase 58b).
func (o *Operations) countCancels(ctx context.Context, all []reservationSource, sc sharerScope, opt Options) {
	_, cancel, _, _ := splitCancelled(all, opt.Reservation)
	ropt := opt.Reservation
	ropt.CancellationSync = true // counted with the switch off too
	if sharers, err := sharerCancelPlan(ctx, cancel, sc, ropt, opt.Store); err == nil {
		o.Cancels += len(sharers)
	}
	for _, r := range cancel {
		rid := strings.TrimSpace(r.res.ReservationID)
		if _, ps, _ := transform.Cancel(r.res, opt.Reservation); transform.HasErrors(ps) {
			continue
		}
		if done, _ := cancelDoneInStore(ctx, opt.Store, rid); !done {
			o.Cancels++
		}
	}
}

// countReinstate counts a reservation in OPERA Cloud that a run with cancellationSync on would
// reinstate (phase 59f, reinstateDue), counted with the switch off too.
func (o *Operations) countReinstate(ctx context.Context, src reservationSource, rid string, opt Options) {
	ropt := opt.Reservation
	ropt.CancellationSync = true
	if cl, err := reinstateDue(ctx, opt.Store, rid, src, ropt); err == nil && cl > 0 {
		o.Reinstates++
	}
}

// countARAccount counts a profile the run sends or already holds that has an AR number and no
// AR account yet.
func (o *Operations) countARAccount(ctx context.Context, src profileSource, st *store.Store) {
	if transform.ARNumber(src.profile) == "" {
		return
	}
	if st != nil {
		if j, ok, err := st.Get(ctx, store.EntityProfile, src.v5, store.StepARAccount); err == nil && ok && j.Status == store.Done {
			return
		}
	}
	o.ARAccounts++
}

// countReservation counts the check-in and the block link of a reservation the run creates
// (created) or that is in OPERA Cloud already. later: its block is left out of the create, or,
// for a reservation the run updates (updated), a block link is still to make after the update
// (phase 59c: the link follows the export, not the job an older export left).
func (o *Operations) countReservation(ctx context.Context, src reservationSource, rid string, created, later, updated bool, opt Options) {
	// The rule of checkIns (checkin.go): the arrival day only; an invalid check-in is reported
	// by the live post and not counted here.
	if stay, ps, ok := transform.CheckIn(src.res, opt.Reservation); ok && !transform.HasErrors(ps) {
		if done, _ := isStepDone(ctx, opt.Store, rid, store.StepCheckIn); done {
			// checked in by an earlier run
		} else if stay.Arrival == opt.Reservation.BusinessDate {
			o.CheckIns.Planned++
		} else {
			o.CheckIns.OtherDate++
		}
	}
	switch {
	case created && later:
		o.BlockLinks.Later++
	case created && hasBlock(src):
		o.BlockLinks.AtCreate++
	case updated:
		if later {
			o.BlockLinks.Later++
		}
	case !created && opt.Store != nil:
		// Posted by an earlier run without its block: the link still waits in the store.
		if j, ok, err := opt.Store.Get(ctx, store.EntityReservation, rid, store.StepBlockLink); err == nil && ok && j.Status != store.Done {
			o.BlockLinks.Later++
		}
	}
}

func hasBlock(src reservationSource) bool {
	for _, rs := range src.res.RoomStays {
		if strings.TrimSpace(rs.InventoryBlockCode) != "" {
			return true
		}
	}
	return false
}

// countShares counts the share pairs of the run that are not combined yet.
func (o *Operations) countShares(ctx context.Context, srcs []reservationSource, opt Options) {
	for _, pr := range pairShares(srcs, opt.Reservation, reservationInCloud(ctx, opt.Store)).pairs {
		if done, _ := isStepDone(ctx, opt.Store, pr.joinID, store.StepCombineShare); !done {
			o.Shares++
		}
	}
}
