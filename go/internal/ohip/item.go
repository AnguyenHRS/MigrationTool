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

// ItemAvailability gives the available count of each item code per date (YYYY-MM-DD) from
// start to end, both included. A code the answer leaves out (not sellable on reservations)
// has no entry.
func (c *Client) ItemAvailability(ctx context.Context, start, end string, codes []string) (map[string]map[string]int, error) {
	body, err := c.itemInventory(ctx, start, end, codes)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]int{}
	for _, it := range body.ItemsInventory {
		days := map[string]int{}
		for _, d := range it.Inventories {
			days[firstN(d.Date, 10)] = d.Available
		}
		out[it.Code] = days
	}
	return out, nil
}
