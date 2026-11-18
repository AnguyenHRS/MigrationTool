package transform

import (
	"sort"
	"time"
)

// ItemNeed is how many of an inventory item a reservation takes on one date.
type ItemNeed struct {
	Code, Date string
	Quantity   int
}

// ItemNeeds lists the inventory items of a create body per code and date (both ends of the
// item's time span included; without one, the nights of the stay), and the date range to read.
func ItemNeeds(body *ReservationBody) (needs []ItemNeed, start, end string) {
	if body == nil || len(body.Reservations.Reservation) == 0 {
		return nil, "", ""
	}
	r := body.Reservations.Reservation[0]
	if r.InventoryItems == nil || r.RoomStay == nil {
		return nil, "", ""
	}
	sum := map[[2]string]int{}
	for _, it := range r.InventoryItems.Item {
		from, to := r.RoomStay.ArrivalDate, ""
		if r.RoomStay.DepartureDate == from {
			to = from // a day use takes the item on its one day (phase 27a)
		} else if d, err := time.Parse(time.DateOnly, r.RoomStay.DepartureDate); err == nil {
			to = d.AddDate(0, 0, -1).Format(time.DateOnly)
		}
		if it.TimeSpan != nil && it.TimeSpan.Start != "" && it.TimeSpan.End != "" {
			from, to = it.TimeSpan.Start, it.TimeSpan.End
		}
		d, err := time.Parse(time.DateOnly, from)
		last, err2 := time.Parse(time.DateOnly, to)
		if err != nil || err2 != nil {
			continue
		}
		for ; !d.After(last); d = d.AddDate(0, 0, 1) {
			sum[[2]string{it.Item.Code, d.Format(time.DateOnly)}] += it.Quantity
		}
	}
	for k, q := range sum {
		needs = append(needs, ItemNeed{Code: k[0], Date: k[1], Quantity: q})
		if start == "" || k[1] < start {
			start = k[1]
		}
		if k[1] > end {
			end = k[1]
		}
	}
	sort.Slice(needs, func(i, j int) bool {
		if needs[i].Code != needs[j].Code {
			return needs[i].Code < needs[j].Code
		}
		return needs[i].Date < needs[j].Date
	})
	return needs, start, end
}
