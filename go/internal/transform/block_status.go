package transform

import (
	"fmt"
	"strings"

	"oxi2ohip/internal/oxi"
)

// Block status path (phase 28a). OPERA Cloud lets a block go only to the statuses its flow
// allows, so a block created in its start status (INQ) may need several putBlockStatus calls
// to reach its V5 status. The flow is read from the catalogue (getNextBlockStatusCodes); without
// one the block keeps the single hop that worked on UAT (INQ -> DEF, 2026-10-22).

// BlockStatusHop is one putBlockStatus call: the status entered and the reservation type sent
// with it (a type of the nature of that status: deduct or not).
type BlockStatusHop struct {
	To              string
	ReservationType string
}

// Hops lists every call of the change in order: the intermediate statuses, then the target.
func (c BlockStatusChange) Hops() []BlockStatusHop {
	return append(append([]BlockStatusHop(nil), c.Via...), BlockStatusHop{To: c.To, ReservationType: c.ReservationType})
}

// StatusPath is the shortest way through flow (status -> its next statuses, in the hotel's
// order) from one status to another: the statuses entered, the last one is to. Equal
// shortest paths take the first by the flow's order. from == to gives an empty path.
func StatusPath(flow map[string][]string, from, to string) ([]string, bool) {
	from, to = strings.ToUpper(strings.TrimSpace(from)), strings.ToUpper(strings.TrimSpace(to))
	if from == to {
		return nil, true
	}
	prev := map[string]string{from: ""}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range flowNext(flow, cur) {
			n = strings.ToUpper(n)
			if _, seen := prev[n]; seen {
				continue
			}
			prev[n] = cur
			if n == to {
				var path []string
				for s := to; s != from; s = prev[s] {
					path = append([]string{s}, path...)
				}
				return path, true
			}
			queue = append(queue, n)
		}
	}
	return nil, false
}

// flowNext looks a status up without caring for the case of the keys.
func flowNext(flow map[string][]string, status string) []string {
	if n, ok := flow[status]; ok {
		return n
	}
	for k, n := range flow {
		if strings.EqualFold(k, status) {
			return n
		}
	}
	return nil
}

// statusRoute is what a block body keeps to plan a status change from any status, which the
// update needs when the cloud block is not in the start status.
type statusRoute struct {
	flow   map[string][]string                 // nil: unknown, one hop
	typeOf func(status string) (string, error) // reservation type of a status entered
}

// change plans the change of a block from one status to its target. rt is the reservation
// type of the target. With a flow the way is the shortest path and every status entered gets
// its type; without one it is one hop. An error says why there is no way.
func (r statusRoute) change(from, to, rt string) (*BlockStatusChange, error) {
	c := &BlockStatusChange{From: from, To: to, ReservationType: rt}
	if r.flow == nil {
		return c, nil
	}
	path, ok := StatusPath(r.flow, from, to)
	if !ok {
		return nil, fmt.Errorf("no way from status %s to %s in OPERA Cloud's block status flow (%s -> %s)", from, to, from, strings.Join(flowNext(r.flow, from), ", "))
	}
	for _, s := range path[:max(len(path)-1, 0)] {
		t, err := r.typeOf(s)
		if err != nil {
			return nil, fmt.Errorf("status %s lies on the way from %s to %s and needs a reservation type: %w", s, from, to, err)
		}
		c.Via = append(c.Via, BlockStatusHop{To: s, ReservationType: t})
	}
	return c, nil
}

// skippedStatusTypes are OPERA Cloud's room status types of a block that holds no business:
// a V5 block in such a status is not migrated (user, 2026-11-19, phase 28b). The types are
// OPERA's own (BlockStatusCodeStatusType), so the rule holds whatever a hotel names its codes
// (HRSSG: CXL, LOS, RGT).
var skippedStatusTypes = map[string]bool{"Cancel": true, "Lost": true, "Refused": true}

// BlockSkipped says why a V5 block is not migrated because its status maps to a cancelled,
// lost or refused status in OPERA Cloud. Without the status's type in the catalogue (no
// snapshot, or one from before phase 20g2) nothing is skipped and the block is posted as
// before; an unmapped status is left to Block() to report.
func BlockSkipped(x *oxi.Block, opt BlockOptions) (string, bool) {
	status, typ := blockStatusType(x, opt)
	if !skippedStatusTypes[typ] {
		return "", false
	}
	return fmt.Sprintf("V5 block status %s is %s in OPERA Cloud (%s): not migrated", trim(x.BookingStatus), typ, status), true
}

// deductStatusTypes are the room status types whose block takes its rooms out of the house
// (catalogue of PDXSIN and HRSSG: TENT, DEF, ALLO are DeductInv, ACT is Actual). Inquiry,
// NonDeductInv (PRO) and Waitlist blocks hold no house rooms.
var deductStatusTypes = map[string]bool{"DeductInv": true, "Actual": true}

// BlockDeducts tells whether the V5 block's status maps to an OPERA Cloud status that deducts
// house inventory, with the cloud status. known is false when the catalogue does not give the
// status's type (no snapshot, an older one, an unmapped status): the caller then keeps
// counting the block as deducting, as before.
func BlockDeducts(x *oxi.Block, opt BlockOptions) (status string, deducts, known bool) {
	status, typ := blockStatusType(x, opt)
	if typ == "" {
		return status, true, false
	}
	return status, deductStatusTypes[typ], true
}

// blockStatusType is the block's cloud status and that status's room status type; "" for
// what the mapping or the catalogue does not give.
func blockStatusType(x *oxi.Block, opt BlockOptions) (status, typ string) {
	cat := opt.Resolver.Catalogue
	v5 := strings.TrimSpace(x.BookingStatus)
	if cat == nil || v5 == "" || opt.Resolver.Mapping == nil {
		return "", ""
	}
	status, err := opt.Resolver.Code(mapBlockStatus, v5)
	if err != nil {
		return "", ""
	}
	return status, cat.BlockStatusType(status)
}
