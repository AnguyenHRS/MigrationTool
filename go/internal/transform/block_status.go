package transform

import (
	"fmt"
	"strings"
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
