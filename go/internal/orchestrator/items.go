package orchestrator

import (
	"context"
	"fmt"
	"sort"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// itemsLock is the run-wide lock key of the inventory-item check: a reservation with items is
// checked and created while holding it, so the next one sees OPERA's count after it.
const itemsLock = "inventoryItems"

// shortItems reads OPERA's item availability and returns, per short item code, the first
// date it is short ("<date>: <needed> needed, <available> available"). An item the answer
// leaves out (not sellable on reservations) is short on every date.
func (p *resPoster) shortItems(ctx context.Context, needs []transform.ItemNeed, start, end string) (map[string]string, error) {
	var codes []string
	seen := map[string]bool{}
	for _, n := range needs {
		if !seen[n.Code] {
			seen[n.Code] = true
			codes = append(codes, n.Code)
		}
	}
	have, err := p.opt.Cloud.ItemAvailability(ctx, start, end, codes)
	if err != nil {
		return nil, err
	}
	short := map[string]string{}
	for _, n := range needs {
		if _, done := short[n.Code]; done {
			continue
		}
		days, listed := have[n.Code]
		switch {
		case !listed:
			short[n.Code] = "not sellable on reservations in OPERA Cloud"
		case days[n.Date] < n.Quantity:
			short[n.Code] = fmt.Sprintf("%s: %d needed, %d available", n.Date, n.Quantity, days[n.Date])
		}
	}
	return short, nil
}

// waitForItems parks the reservation on its short items ("item:<code>"): it is not posted
// and goes once a later run finds them available (decisions.md 2026-10-26).
func (p *resPoster) waitForItems(ctx context.Context, hash string, short map[string]string) outcome {
	st := p.opt.Store
	var missing []string
	for code, why := range short {
		missing = append(missing, "item:"+code)
		p.issue(transform.SeverityPending, "RoomStay/InventoryItems", code, "inventory item "+code+" not available ("+why+"): the reservation waits")
	}
	sort.Strings(missing)
	j, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepCreate, p.src.file, hash)
	if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
		_, err = st.Wait(ctx, j, missing)
	}
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	return outWaiting
}
