package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Reservation update (phase 19c): a reservation in the cloud whose export changed is updated
// with the whole V5 reservation (putReservation, ids carried over by
// transform.ReservationUpdate), when it is still before arrival in the cloud. Its routing and
// fixed charges are re-synced after it, and an in-house V5 reservation is checked in by the
// check-in post-phase once the update is done.

// scrubbedErr is an error whose text has this job's tokens and card numbers removed; errors.As
// still finds the OHIP error inside, so a definite refusal stays definite.
type scrubbedErr struct {
	err  error
	text string
}

func (e scrubbedErr) Error() string { return e.text }
func (e scrubbedErr) Unwrap() error { return e.err }

// reservationUpdate returns the update and the gate of one changed reservation. The gate's read
// is reused by the first attempt of the update, so a run reads the reservation once before it
// sends.
func (p *resPoster) reservationUpdate() (updateFunc, func(context.Context, string) (string, error)) {
	update, gate, _ := p.reservationUpdateCompare(nil)
	return update, gate
}

// reservationUpdateCompare is reservationUpdate with the compare of a reservation found by its
// PMSID (phase 59h): this export's update built on the gate's read and checked against that read
// with the read-back's checks (transform.CheckReservationUpdate); the read stays for the update.
// raw is the transformed body of this export.
func (p *resPoster) reservationUpdateCompare(raw []byte) (updateFunc, func(context.Context, string) (string, error), compareFunc) {
	var first *transform.CloudReservation
	read := func(ctx context.Context, cloudID string) (transform.CloudReservation, error) {
		raw, err := p.opt.Cloud.ReservationForUpdate(ctx, cloudID)
		if err != nil {
			return transform.CloudReservation{}, err
		}
		return transform.ParseCloudReservation(raw)
	}
	gate := func(ctx context.Context, cloudID string) (string, error) {
		c, err := read(ctx, cloudID)
		if err != nil {
			return "", err
		}
		first = &c
		if !c.Updatable() {
			return "status in OPERA Cloud is " + c.Status + "; only a reservation before arrival is updated", nil
		}
		return "", nil
	}
	update := func(ctx context.Context, cloudID string, raw []byte) error {
		var body transform.ReservationBody
		if err := json.Unmarshal(raw, &body); err != nil {
			return fmt.Errorf("reservation body: %w", err)
		}
		// The block link job follows this export before anything is sent (phase 59c).
		if err := p.followExportBlock(ctx); err != nil {
			return fmt.Errorf("block link: %w", err)
		}
		// A block link still to make (the reservation was taken out of its block for a block
		// shift, phase 19f, or its block came later): the update moves the reservation without
		// the block, and the block link step adds it after.
		if j, ok, err := p.opt.Store.Get(ctx, store.EntityReservation, p.rid, store.StepBlockLink); err != nil {
			return err
		} else if ok && j.Status != store.Done && body.DropBlock() {
			p.issue(transform.SeverityWarning, blockLinkField, "", "updated without its block: the block link step links it after the update")
		}
		var cloud transform.CloudReservation
		if first != nil {
			cloud, first = *first, nil
		} else {
			c, err := read(ctx, cloudID)
			if err != nil {
				return err
			}
			cloud = c
		}
		put, want, ps := transform.ReservationUpdate(&body, cloud, cloudID)
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		if transform.HasErrors(ps) {
			return readBackError("putReservation not sent: the update has errors")
		}
		send := func(put transform.PutReservationBody) error {
			data, err := json.Marshal(put)
			if err != nil {
				return err
			}
			if m := leftProfile.Find(data); m != nil {
				return readBackError("placeholder " + string(m) + " left in the update; not sent")
			}
			send, err := p.withTokens(data)
			if err != nil {
				return readBackError(err.Error())
			}
			// The audit copy keeps the built body (card placeholders), never the one sent.
			sctx := ohip.WithAuditBody(ctx, data)
			if reservationAdds(want, cloud) {
				sctx = ohip.NoRepeat(sctx) // a new note, trace, alert or package has no id yet
			}
			if err := p.opt.Cloud.UpdateReservation(sctx, cloudID, send); err != nil {
				return scrubbedErr{err, p.scrub(err.Error())}
			}
			return nil
		}
		// A leg leaving a share gets its new rate first, still in the shared room: OPERA prices
		// the leg on its own when it leaves (a NORATE leg was refused, RSV01491). Only the rate:
		// a block or room type sent to a sharing guest moves the whole share (phase 58c).
		v5Room := transform.PutRoom(put)
		broken, err := p.breakChangedShare(ctx, cloudID, func(outOfBlock bool) error {
			transform.SetPutRoom(put, cloud.Room)
			transform.KeepCloudStay(put, cloud, outOfBlock)
			return send(put)
		})
		if err != nil {
			return err
		}
		// A reservation without a room in the cloud (a leg that left a share, also when an
		// earlier run broke the share and then failed) gets the rest without a room and its V5
		// room assigned past the rotation and sleep checks, as the share break needs.
		if broken || (cloud.Room == "" && v5Room != "" && len(p.v5Partners()) == 0) {
			// The first step added the new notes and traces: read their ids, so the second
			// step changes them instead of adding them again.
			if broken {
				if cloud, err = read(ctx, cloudID); err != nil {
					return err
				}
				// A share taken out of its block (phase 58c): the guest is updated without its
				// block, and its block link job links it after.
				if p.unblock != nil {
					body.DropBlock()
				}
				var ps []transform.Problem
				if put, want, ps = transform.ReservationUpdate(&body, cloud, cloudID); transform.HasErrors(ps) {
					return readBackError("putReservation after the share break not sent: the update has errors")
				}
			}
			transform.SetPutRoom(put, "")
			if err := send(put); err != nil {
				return err
			}
			if v5Room != "" {
				raw, err := json.Marshal(transform.AssignRoomBody(p.opt.Reservation.HotelID, cloudID, v5Room, true, p.opt.ForceAssignRoom))
				if err != nil {
					return err
				}
				if err := p.opt.Cloud.AssignRoom(ctx, cloudID, raw); err != nil {
					return scrubbedErr{err, "room " + v5Room + ": " + p.scrub(err.Error())}
				}
				if p.opt.ForceAssignRoom {
					p.issue(transform.SeverityWarning, "RoomStay/roomID", v5Room, transform.ForceAssignWarning(v5Room))
				}
			}
		} else if err := send(put); err != nil {
			return err
		}
		after, err := read(ctx, cloudID)
		if err != nil {
			return err
		}
		if diff := transform.CheckReservationUpdate(want, after); len(diff) > 0 {
			return readBackError("putReservation accepted the update but the read-back differs: " + strings.Join(diff, "; "))
		}
		// Phase 58c: every guest of the share taken out of its block is linked now, before
		// another booking of the run takes the rooms; a refused link waits with its job.
		if p.unblock != nil {
			p.relinkShare(ctx)
			p.unblock = nil
		}
		return nil
	}
	compare := func(ctx context.Context, cloudID string) (string, error) {
		var body transform.ReservationBody
		if err := json.Unmarshal(raw, &body); err != nil {
			return "", fmt.Errorf("reservation body: %w", err)
		}
		cloud := first
		if cloud == nil {
			c, err := read(ctx, cloudID)
			if err != nil {
				return "", err
			}
			first, cloud = &c, &c
		}
		_, want, ps := transform.ReservationUpdate(&body, *cloud, cloudID)
		if transform.HasErrors(ps) {
			return "the update has errors", nil // the update reports them and is not sent
		}
		return strings.Join(transform.CheckReservationUpdate(want, *cloud), "; "), nil
	}
	return update, gate, compare
}

// resync makes the routing and fixed-charge steps of a reservation just updated run again in
// this call: they read the cloud and add what the new export has (a changed entry is
// reported, never added next to the old one).
func (p *resPoster) resync(ctx context.Context, hash string) {
	st := p.opt.Store
	for _, step := range []string{store.StepRouting, store.StepFixedCharges} {
		if _, ok, err := st.Get(ctx, store.EntityReservation, p.rid, step); err == nil && ok {
			if _, err := st.Requeue(ctx, store.EntityReservation, p.rid, step, p.src.file, hash, 0); err != nil {
				p.issue(transform.SeverityError, "", "", step+": "+err.Error())
			}
		}
	}
}

// recheckFixedCharges makes the fixed-charge step run again when the export changed although the
// reservation request did not (phase 62f, R-04): the charges are not part of that request, so a
// charge added, changed or removed alone was never seen. An export older than the one the step or
// the reservation last used is left alone: it must not bring back what a newer one removed.
func (p *resPoster) recheckFixedCharges(ctx context.Context, hash string) {
	st, label := p.opt.Store, p.src.res.Label
	j, ok, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepFixedCharges)
	if err == nil && (!ok || j.Status != store.Done || j.FileHash == hash || label > 0 && j.Label > label) {
		return
	}
	var older bool
	if err == nil {
		_, older, err = olderThanCloud(ctx, st, store.EntityReservation, p.rid, label)
	}
	if err == nil && !older {
		_, err = st.Requeue(ctx, store.EntityReservation, p.rid, store.StepFixedCharges, p.src.file, hash, label)
	}
	if err != nil {
		p.issue(transform.SeverityError, "", "", store.StepFixedCharges+": "+err.Error())
	}
}

// breakChangedShare separates the reservation from a share that is not the one V5 now has (user
// decision 2026-11-02): the cloud share partner is another reservation than the V5 partner, or
// V5 has no share any more. It runs inside the update, before the PUT, with combineShares on;
// the combine post-phase then joins the new pair. The shares are read first, so a re-run or a
// run after a lost answer never breaks twice; the two legs of a share may update at the same
// moment, hence one lock for every break of the run.
func (p *resPoster) breakChangedShare(ctx context.Context, cloudID string, before func(outOfBlock bool) error) (bool, error) {
	if !p.opt.CombineShares {
		return false, nil
	}
	st := p.opt.Store
	partners := p.v5Partners()
	want := map[string]bool{} // their cloud IDs (a partner not posted yet has none)
	// An embedded sharer also shares with the other sharers of its message: OPERA lists them,
	// and V5 names them only on the main leg (phase 58a). The stored share legs keep
	// v5Partners() alone, as the old tool's columns do.
	for _, v5 := range append(slices.Clone(partners), p.src.coSharers...) {
		if id, ok, err := st.DstID(ctx, store.EntityReservation, v5); err == nil && ok {
			want[id] = true
		}
	}
	partner := strings.Join(partners, ", ")
	if p.locks != nil {
		defer p.locks.lock("shares")()
	}
	have, err := p.opt.Cloud.ReservationShares(ctx, cloudID)
	if err != nil {
		return false, fmt.Errorf("shares: read reservation %s: %w", cloudID, err)
	}
	var other []string
	for _, h := range have {
		if !want[h] {
			other = append(other, h)
		}
	}
	if len(other) == 0 {
		return false, nil
	}
	// Phase 58c: a share with a guest in a block is taken out of the block first; checked
	// before any call, and the link jobs are recorded before the first one.
	legs, inBlock, err := p.shareLegs(ctx, cloudID, have)
	if err != nil {
		return false, err
	}
	if inBlock {
		why, err := p.unblockRefusal(ctx, legs)
		if err != nil {
			return false, err
		}
		if why != "" {
			return false, readBackError("share break not sent: the share is in a block and is taken out of it for the break, but " + why +
				"; nothing was sent, the next post tries again")
		}
		if err := p.recordUnblock(ctx, cloudID, legs); err != nil {
			return false, err
		}
		if err := p.unlinkShare(ctx); err != nil {
			return false, p.rollbackUnblock(ctx, err)
		}
	}
	if err := before(inBlock); err != nil {
		if inBlock {
			return false, p.rollbackUnblock(ctx, err)
		}
		return false, err
	}
	if err := p.opt.Cloud.BreakShare(ctx, cloudID); err != nil {
		err = scrubbedErr{err, "share break: " + p.scrub(err.Error())}
		if inBlock {
			return false, p.rollbackUnblock(ctx, err)
		}
		return false, err
	}
	if have, err = p.opt.Cloud.ReservationShares(ctx, cloudID); err != nil {
		return false, fmt.Errorf("shares: read reservation %s: %w", cloudID, err)
	}
	if len(have) > 0 {
		err := readBackError("deleteShareReservation accepted but reservation " + cloudID + " still shares with " + strings.Join(have, ", "))
		if inBlock {
			return false, p.rollbackUnblock(ctx, err)
		}
		return false, err
	}
	if inBlock {
		if err := p.retargetLeaving(ctx, cloudID); err != nil {
			p.issue(transform.SeverityError, blockLinkField, "", err.Error())
		}
		p.issue(transform.SeverityWarning, shareField, "", "share taken out of its block for the break (phase 58c): its guests are linked back to their blocks after the update")
	}
	what := "V5 has no share any more"
	if partner != "" {
		what = "the V5 share partner is " + partner
	}
	p.issue(transform.SeverityWarning, shareField, partner, "share with "+strings.Join(other, ", ")+" broken ("+what+")")
	p.markBrokenJoins(ctx, cloudID, other)
	// The combine job of this leg, if it joined the old share, runs again for the new pair; a
	// leg with no V5 share any more has no new pair to join.
	if partner == "" {
		return true, nil
	}
	if _, ok, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepCombineShare); err == nil && ok {
		if _, err := st.Requeue(ctx, store.EntityReservation, p.rid, store.StepCombineShare, p.src.file, "break|"+cloudID, 0); err != nil {
			p.issue(transform.SeverityError, shareField, "", err.Error())
		}
	}
	return true, nil
}

// markBrokenJoins marks the combine jobs of the joins a break ended (phase 18k): this leg's own
// (it joined a main leg in other) and those of the legs in other that joined this one. Their
// jobs no longer count as done, so a later export that shares the legs again combines them
// again, whichever leg broke the share; without a V5 share they are no open step either.
func (p *resPoster) markBrokenJoins(ctx context.Context, cloudID string, other []string) {
	st := p.opt.Store
	mark := func(rid, mainCloud string) {
		if _, err := st.MarkCombineBroken(ctx, rid, mainCloud); err != nil {
			p.issue(transform.SeverityError, shareField, rid, err.Error())
		}
	}
	for _, h := range other {
		mark(p.rid, h)
		legs, err := st.CreatesWithCloudID(ctx, store.EntityReservation, h)
		if err != nil {
			p.issue(transform.SeverityError, shareField, h, err.Error())
			continue
		}
		for _, leg := range legs {
			mark(leg, cloudID)
		}
	}
}

// v5Partners are the V5 share partners of the reservation: the main leg of an embedded sharer,
// the sharers of an in-house share message's main leg, else the reservation mfshareCode names.
func (p *resPoster) v5Partners() []string {
	switch {
	case p.src.embeddedIn != "":
		return []string{p.src.embeddedIn}
	case len(p.src.sharers) > 0:
		return p.src.sharers
	}
	if sh, ok := transform.Share(p.src.res); ok {
		return sh.Partners
	}
	return nil
}
