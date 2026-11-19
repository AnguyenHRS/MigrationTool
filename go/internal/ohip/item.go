package ohip

import (
	"context"
	"time"

	"oxi2ohip/internal/ohip/gen/inv"
)

// itemInventoryBody is the part of a getItemInventory answer the tool reads.
type itemInventoryBody struct {
	ItemsInventory []struct {
		Code        string `json:"code"`
		Name        string `json:"name"`
		Inventories []struct {
			Date      string `json:"date"`
			Available int    `json:"available"`
		} `json:"inventories"`
	} `json:"itemsInventory"`
}

// itemInventory calls getItemInventory (inv.json) for the items sellable on reservations.
// Without sellInReservation=true UAT returns no items at all (checked 2026-10-26).
func (c *Client) itemInventory(ctx context.Context, start, end string, codes []string) (*itemInventoryBody, error) {
	const op = "getItemInventory"
	from, to, err := dateRange(op, start, end)
	if err != nil {
		return nil, err
	}
	sell := true
	p := &inv.GetItemInventoryParams{StartDate: &from, EndDate: &to, SellInReservation: &sell}
	if len(codes) > 0 {
		p.ItemCode = &codes
	}
	var body itemInventoryBody
	if _, err := decodeOptional(op, &body)(c.inv.GetItemInventory(ctx, c.cfg.HotelID, p)); err != nil {
		return nil, err
	}
	return &body, nil
}

// GetItemCodes lists the inventory items sellable on reservations by their item code (the
// catalogue list itemCodes). getItemCodesLOV is not used: it gives item IDs (HRSSG extra bed
// 75842, code E72924), and a reservation sent with the ID got HTTP 500 on UAT (2026-10-26).
func (c *Client) GetItemCodes(ctx context.Context) ([]ListItem, error) {
	today := time.Now().UTC().Format(time.DateOnly)
	body, err := c.itemInventory(ctx, today, today, nil)
	if err != nil {
		return nil, err
	}
	var out []ListItem
	for _, it := range body.ItemsInventory {
		if it.Code != "" {
			out = append(out, ListItem{Code: it.Code, Description: it.Name})
		}
	}
	return out, nil
}

// itemMaxDays: getItemInventory refuses a longer span. UAT PDXSIN answered a 499-day range
// with HTTP 400 "The time span allowed by this API is 90 only" (OPERAWS-ODE09998, 2026-11-19).
const itemMaxDays = 90

// ItemAvailability gives the available count of each item code per date (YYYY-MM-DD) from
// start to end, both included, asking in windows of at most 90 days. A code no answer lists
// (not sellable on reservations) has no entry.
func (c *Client) ItemAvailability(ctx context.Context, start, end string, codes []string) (map[string]map[string]int, error) {
	from, to, err := dateRange("getItemInventory", start, end)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]int{}
	for ws := from.Time; !ws.After(to.Time); ws = ws.AddDate(0, 0, itemMaxDays) {
		we := ws.AddDate(0, 0, itemMaxDays-1)
		if we.After(to.Time) {
			we = to.Time
		}
		body, err := c.itemInventory(ctx, ws.Format(time.DateOnly), we.Format(time.DateOnly), codes)
		if err != nil {
			return nil, err
		}
		for _, it := range body.ItemsInventory {
			days := out[it.Code]
			if days == nil {
				days = map[string]int{}
				out[it.Code] = days
			}
			for _, d := range it.Inventories {
				days[firstN(d.Date, 10)] = d.Available
			}
		}
	}
	return out, nil
}
