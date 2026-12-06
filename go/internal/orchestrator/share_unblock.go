package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 58c (decisions.md 2026-12-05): a share whose break is due and that has a guest in a
// block is taken out of the block before the break, and every guest is linked back after it.
// UAT HRSSG 2026-12-05 showed why: OPERA refuses a break whose guest's block has no room left
// (RSV01155; with overrideInventoryCheck GEN09999), and a block or room type sent to one sharing
// guest moves the whole share. Out of the block the break needs house rooms only; the links
// back then each need a block room, and a link refused for want of one waits with the grid to
// raise, the share already broken as V5 has it.
//
// The order holds the run safe at every step: the block link jobs are recorded before the first
// call (a run that stops after the unlink links the guests back on the next post, as the block
// shift of phase 19f), and a refused rate step or break links every guest back to the block it
// had in the cloud.

// unblockLeg is one guest of the cloud share being broken.
type unblockLeg struct {
	cloudID   string
	rid       string          // its V5 ID (the create job's src_id)
	file      string          // its newest job file
	block     string          // the cloud block ID it was in before the unlink ("" when none)
	blockCode string          // that block's V5 code
	stay      json.RawMessage // its room stay as read before the unlink
}

// unblocked is the share this update took out of its block.
type unblocked struct {
	legs []unblockLeg
	hash string // this attempt's suffix of the block link jobs' hash
}

// shareLegs reads the room stay of the reservation and of every guest it shares with, and tells
// whether any of them is in a block.
func (p *resPoster) shareLegs(ctx context.Context, cloudID string, have []string) ([]unblockLeg, bool, error) {
	seen := map[string]bool{}
	var legs []unblockLeg
	inBlock := false
	for _, id := range append([]string{cloudID}, have...) {
		if seen[id] {
			continue
		}
		seen[id] = true
		stay, err := p.opt.Cloud.GetReservationRoomStay(ctx, id)
		if err != nil {
			return nil, false, fmt.Errorf("shares: read reservation %s: %w", id, err)
		}
		l := unblockLeg{cloudID: id, stay: stay, block: transform.RoomStayBlock(stay)}
		inBlock = inBlock || l.block != ""
		legs = append(legs, l)
	}
	return legs, inBlock, nil
}

// unblockRefusal checks, before any call, that the share may be taken out of its block (as the
// block shift, decisions.md 2026-11-04): every guest was posted by this tool and is before
// arrival, every block was created by this tool, and the house has a room for every night of
// the guests once out of the block and broken. It fills in the legs' V5 IDs, files and block
// codes. A non-empty answer says why not; nothing is sent then.
func (p *resPoster) unblockRefusal(ctx context.Context, legs []unblockLeg) (string, error) {
	st := p.opt.Store
	for i := range legs {
		l := &legs[i]
		rids, err := st.CreatesWithCloudID(ctx, store.EntityReservation, l.cloudID)
		if err != nil {
			return "", err
		}
		switch len(rids) {
		case 0:
			return "reservation " + l.cloudID + " of the share was not posted by this tool", nil
		case 1:
		default:
			return "reservation " + l.cloudID + " of the share is the cloud ID of " + strings.Join(rids, ", ") + " (one cloud ID for two V5 records: check the job store)", nil
		}
		l.rid = rids[0]
		if l.file, err = newestFile(ctx, st, l.rid); err != nil {
			return "", err
		}
		if l.rid == p.rid {
			l.file = p.src.file
		} else {
			s, err := p.opt.Cloud.GetReservationStay(ctx, l.cloudID)
			if err != nil {
				return "", fmt.Errorf("shares: read reservation %s: %w", l.cloudID, err)
			}
			if !transform.UpdatableStatus(s.Status) {
				return "reservation " + l.cloudID + " of the share is " + s.Status + " in OPERA Cloud", nil
			}
		}
		if l.block == "" {
			continue
		}
		codes, err := st.CreatesWithCloudID(ctx, store.EntityBlock, l.block)
		if err != nil {
			return "", err
		}
		if len(codes) != 1 {
			return "block " + l.block + " of reservation " + l.cloudID + " was not created by this tool", nil
		}
		l.blockCode = codes[0]
	}
	short, err := p.houseForUnblock(ctx, legs)
	if err != nil {
		return "", err
	}
	if len(short) > 0 {
		return "the hotel has no room for the share out of its block (" + strings.Join(short, "; ") + ")", nil
	}
	return "", nil
}

// houseForUnblock: the house rooms the guests need out of the block once the share is broken:
// one room for the leaving guest, one for the guests that stay together, per night and room type.
func (p *resPoster) houseForUnblock(ctx context.Context, legs []unblockLeg) ([]string, error) {
	need := map[string]map[string]int{}
	add := func(nights map[string]string) {
		for n, rt := range nights {
			if need[rt] == nil {
				need[rt] = map[string]int{}
			}
			need[rt][n]++
		}
	}
	rest := map[string]string{}
	for _, l := range legs {
		nights := transform.RoomStayNights(l.stay)
		if l.rid == p.rid {
			add(nights)
			continue
		}
		for n, rt := range nights {
			if _, ok := rest[n]; !ok {
				rest[n] = rt
			}
		}
	}
	add(rest)
	var first, last string
	for _, byNight := range need {
		for n := range byNight {
			if first == "" || n < first {
				first = n
			}
			if n > last {
				last = n
			}
		}
	}
	if first == "" {
		return nil, nil
	}
	from, err1 := time.Parse(time.DateOnly, first)
	to, err2 := time.Parse(time.DateOnly, last)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	avail, err := p.opt.Cloud.GetAvailability(ctx, from, to)
	if err != nil {
		return nil, fmt.Errorf("house availability: %w", err)
	}
	return gridShortfalls(need, nil, avail), nil
}

// newestFile is the file of the reservation's newest done job (its update, else its create).
func newestFile(ctx context.Context, st *store.Store, rid string) (string, error) {
	for _, step := range []string{store.StepUpdate, store.StepCreate} {
		j, ok, err := st.Get(ctx, store.EntityReservation, rid, step)
		if err != nil {
			return "", err
		}
		if ok && j.Status == store.Done && j.File != "" {
			return j.File, nil
		}
	}
	return "", nil
}

// recordUnblock records, before any call, a block link job for every guest in a block: back to
// the block it has now. The leaving guest's job is turned to its V5 block once the break is done
// (retargetLeaving); until then a run that stops halfway puts the share back where it was.
func (p *resPoster) recordUnblock(ctx context.Context, cloudID string, legs []unblockLeg) error {
	u := &unblocked{legs: legs, hash: fmt.Sprintf("unblock %s %d", cloudID, time.Now().UnixNano())}
	for _, l := range legs {
		if l.block == "" {
			continue
		}
		if _, err := p.opt.Store.Requeue(ctx, store.EntityReservation, l.rid, store.StepBlockLink, l.file, l.blockCode+"|"+u.hash, 0); err != nil {
			return err
		}
	}
	p.unblock = u
	return nil
}

// unlinkShare takes every guest out of its block (its room stay sent back without the block,
// decisions.md 2026-11-04) and reads each back. OPERA may take the whole share out with the first
// call: a guest already out of the block gets none.
func (p *resPoster) unlinkShare(ctx context.Context) error {
	for _, l := range p.unblock.legs {
		if l.block == "" {
			continue
		}
		now, err := p.opt.Cloud.GetReservationRoomStay(ctx, l.cloudID)
		if err != nil {
			return fmt.Errorf("share out of block %s: read reservation %s: %w", l.blockCode, l.cloudID, err)
		}
		if transform.RoomStayBlock(now) == "" {
			continue
		}
		raw, err := transform.BlockUnlinkBody(p.opt.Reservation.HotelID, l.cloudID, now)
		if err != nil {
			return fmt.Errorf("share out of block %s: reservation %s: %w", l.blockCode, l.cloudID, err)
		}
		sent := p.opt.Cloud.UpdateReservation(ctx, l.cloudID, raw)
		if sent != nil && ohip.Definite(sent) {
			return scrubbedErr{sent, "share out of block " + l.blockCode + ": reservation " + l.cloudID + ": " + p.scrub(sent.Error())}
		}
		after, err := p.opt.Cloud.GetReservationRoomStay(ctx, l.cloudID)
		if err != nil {
			return fmt.Errorf("share out of block %s: read back reservation %s: %w", l.blockCode, l.cloudID, err)
		}
		if transform.RoomStayBlock(after) != "" {
			if sent != nil {
				return scrubbedErr{sent, "share out of block " + l.blockCode + ": reservation " + l.cloudID + ": " + p.scrub(sent.Error())}
			}
			return readBackError("share out of block " + l.blockCode + ": accepted, but reservation " + l.cloudID + " is still in the block")
		}
	}
	return nil
}

// relinkShare sends the block link job of every guest of the unblocked share now: back to its
// block for the guests that stay, to its V5 block for the leaving guest. A refused link keeps its
// job (the block link step tries it on every post) and says which grid to raise.
func (p *resPoster) relinkShare(ctx context.Context) []outcome {
	var outs []outcome
	// The guests that stay together first: they had the block room before the break, and a
	// block with no room left for both keeps it for them, not for the guest that left.
	legs := slices.Clone(p.unblock.legs)
	sort.SliceStable(legs, func(i, j int) bool { return legs[i].rid != p.rid && legs[j].rid == p.rid })
	for _, l := range legs {
		j, ok, err := p.opt.Store.Get(ctx, store.EntityReservation, l.rid, store.StepBlockLink)
		if err != nil {
			p.issue(transform.SeverityError, blockLinkField, l.blockCode, err.Error())
			continue
		}
		if !ok || j.Status == store.Done {
			continue
		}
		r := linkBlock(ctx, j, p.opt)
		p.out.problems = append(p.out.problems, r.problems...)
		outs = append(outs, r.profile)
		if r.profile == outFailed {
			code, _, _ := strings.Cut(j.FileHash, "|")
			p.issue(transform.SeverityError, blockLinkField, code, "reservation "+l.cloudID+" ("+l.rid+") is out of block "+code+
				" after its share was broken: raise the grid of block "+code+" in OPERA Cloud for its room type and nights; the block link step links it on every post")
		}
	}
	return outs
}

// rollbackUnblock links every guest back to the block it had before the unlink (a refused rate
// step or break), and returns cause. A guest that cannot be linked keeps its job: the block link
// step tries again on every post.
func (p *resPoster) rollbackUnblock(ctx context.Context, cause error) error {
	for _, o := range p.relinkShare(ctx) {
		if o == outFailed {
			p.issue(transform.SeverityError, shareField, "", "the share was taken out of its block for the break and is not all back in it; the block link step tries again")
			break
		}
	}
	p.unblock = nil
	return cause
}

// retargetLeaving turns the leaving guest's block link job to its V5 block once the break is
// done; a guest without a V5 block has its job closed. The guests that stay keep theirs.
func (p *resPoster) retargetLeaving(ctx context.Context, cloudID string) error {
	st := p.opt.Store
	code := transform.BlockCodeOf(p.src.res)
	if code != "" {
		_, err := st.Requeue(ctx, store.EntityReservation, p.rid, store.StepBlockLink, p.src.file, code+"|"+p.unblock.hash+" leave", 0)
		return err
	}
	j, ok, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepBlockLink)
	if err != nil || !ok || j.Status == store.Done {
		return err
	}
	if j, err = st.Begin(ctx, j); err != nil {
		return err
	}
	_, err = st.Done(ctx, j, cloudID)
	return err
}

// unblockNote is the dry run's line on a share break the post will make (phase 58c), from the job
// store: the cloud partners this reservation was joined with that V5 no longer names. The post
// reads the cloud; this is what the store predicts. "" when it predicts no break.
func unblockNote(ctx context.Context, st *store.Store, src reservationSource, rid, cloudID string, opt transform.ReservationOptions) string {
	if !opt.ShareRoomless {
		return ""
	}
	joined := map[string]string{} // cloud ID -> V5 ID of the guests the store joined to this one
	if j, ok, err := st.Get(ctx, store.EntityReservation, rid, store.StepCombineShare); err == nil && ok && j.Status == store.Done && !j.ShareBroken() && j.DstID != "" {
		for _, m := range mustCreates(ctx, st, j.DstID) {
			joined[j.DstID] = m
		}
		if others, err := st.JoinedTo(ctx, j.DstID); err == nil {
			for _, o := range others {
				if o.SrcID != rid {
					if c, ok, _ := st.DstID(ctx, store.EntityReservation, o.SrcID); ok {
						joined[c] = o.SrcID
					}
				}
			}
		}
	}
	if legs, err := st.JoinedTo(ctx, cloudID); err == nil {
		for _, o := range legs {
			if c, ok, _ := st.DstID(ctx, store.EntityReservation, o.SrcID); ok {
				joined[c] = o.SrcID
			}
		}
	}
	want := map[string]bool{}
	p := &resPoster{src: src, rid: rid}
	for _, v5 := range append(p.v5Partners(), src.coSharers...) {
		want[v5] = true
	}
	var gone []string
	for c, v5 := range joined {
		if !want[v5] {
			gone = append(gone, c+" ("+v5+")")
		}
	}
	if len(gone) == 0 {
		return ""
	}
	sort.Strings(gone)
	return "the share with " + strings.Join(gone, ", ") + " is broken at post time (V5 no longer shares them); when a guest of the share is in a block, " +
		"the post first checks that every guest was posted by this tool and is before arrival and that the hotel has the rooms, takes the share out of the block, " +
		"breaks it and links every guest back (phase 58c); a link refused for want of block rooms waits with the grid to raise"
}

// mustCreates are the V5 IDs whose create made cloudID (none on a store error).
func mustCreates(ctx context.Context, st *store.Store, cloudID string) []string {
	ids, err := st.CreatesWithCloudID(ctx, store.EntityReservation, cloudID)
	if err != nil {
		return nil
	}
	return ids
}
