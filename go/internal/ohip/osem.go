package ohip

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"oxi2ohip/internal/ohip/gen/evm"
	"oxi2ohip/internal/ohip/gen/evmcfg"
)

// S&C / OSEM readers (phase 60a, docs/osem-migration-study.md). All are GETs, so they work
// through the read-only client. Only counts and raw JSON are read here: the field shapes of
// events and catering config are learnt from UAT answers (60b) before any code depends on them.

// OSEMList is the count of one OSEM configuration list of the hotel.
type OSEMList struct {
	Name      string `json:"name"`
	Operation string `json:"operation"`
	Count     int    `json:"count"`
	More      bool   `json:"more,omitempty"` // the answer said hasMore: Count is a lower bound
	Error     string `json:"error,omitempty"`
}

// Page limits of the paged lists. One page is enough: every paged list sends totalResults
// (HRSSG-UAT, menu items 50 with hasMore on a page of 25), which listCount takes as the count.
// The spec gives no limits; HRSSG-UAT refused larger ones with
// HTTP 400 OPERAWS-ODE09998 (phase 60a, 2026-12-12): getFunctionSpaces 100,
// getCateringMenuClasses, getCateringMenuItemClasses and getCateringPackages 25.
const (
	osemPage100 = 100
	osemPage25  = 25
)

// osemListDef is one list: its name, operation, the key of the array in the answer (from the
// evmcfg spec's response schema) and the call. ownHotel counts only the entries whose hotelId is
// the run's hotel, for a list read without a hotel filter.
type osemListDef struct {
	name, op, key string
	ownHotel      bool
	call          func(ctx context.Context, c *Client) (*http.Response, error)
}

var osemLists = []osemListDef{
	{"event types", "getFunctionSpaceEventTypes", "eventTypes", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetFunctionSpaceEventTypes(ctx, &evmcfg.GetFunctionSpaceEventTypesParams{})
	}},
	{"function spaces", "getFunctionSpaces", "functionSpaces", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetFunctionSpaces(ctx, c.cfg.HotelID, &evmcfg.GetFunctionSpacesParams{Limit: ptr(osemPage100)})
	}},
	{"setup styles", "getFunctionSpaceSetupStyles", "setupStyles", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetFunctionSpaceSetupStyles(ctx, &evmcfg.GetFunctionSpaceSetupStylesParams{})
	}},
	{"rental codes", "getCateringRentalCodes", "rentalCodes", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetCateringRentalCodes(ctx, &evmcfg.GetCateringRentalCodesParams{})
	}},
	{"revenue groups", "getRevenueGroups", "revenueGroups", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetRevenueGroups(ctx, &evmcfg.GetRevenueGroupsParams{})
	}},
	{"revenue types", "getRevenueTypes", "revenueTypes", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetRevenueTypes(ctx, &evmcfg.GetRevenueTypesParams{})
	}},
	// The hotelId filter returns an empty list on HRSSG-UAT (2026-12-12), while the unfiltered
	// answer holds the hotel's 14 classes, each with its hotelId (as getInvItemsClassesLOV).
	{"item classes", "getItemClasses", "itemClasses", true, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetItemClasses(ctx, &evmcfg.GetItemClassesParams{})
	}},
	{"inventory items", "getInventoryItems", "items", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetInventoryItems(ctx, c.cfg.HotelID, &evmcfg.GetInventoryItemsParams{})
	}},
	{"menu classes", "getCateringMenuClasses", "menuClassList", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetCateringMenuClasses(ctx, c.cfg.HotelID, &evmcfg.GetCateringMenuClassesParams{Limit: ptr(osemPage25)})
	}},
	{"menu item classes", "getCateringMenuItemClasses", "menuItemClassList", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetCateringMenuItemClasses(ctx, c.cfg.HotelID, &evmcfg.GetCateringMenuItemClassesParams{Limit: ptr(osemPage25)})
	}},
	{"menu items", "getCateringMenuItems", "cateringMenuItems", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetCateringMenuItems(ctx, c.cfg.HotelID, &evmcfg.GetCateringMenuItemsParams{Limit: ptr(osemPage25)})
	}},
	{"menus", "getCateringMenus", "menuList", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetCateringMenus(ctx, c.cfg.HotelID, &evmcfg.GetCateringMenusParams{Limit: ptr(osemPage25)})
	}},
	{"catering packages", "getCateringPackages", "pkgTmplts", false, func(ctx context.Context, c *Client) (*http.Response, error) {
		return c.evmcfg.GetCateringPackages(ctx, c.cfg.HotelID, &evmcfg.GetCateringPackagesParams{Limit: ptr(osemPage25)})
	}},
}

// OSEMListCounts reads every OSEM configuration list of the hotel, one call each. A list that
// cannot be read carries its error; the others are still read.
func (c *Client) OSEMListCounts(ctx context.Context) []OSEMList {
	out := make([]OSEMList, 0, len(osemLists))
	for _, d := range osemLists {
		l := OSEMList{Name: d.name, Operation: d.op}
		var body map[string]json.RawMessage
		resp, err := d.call(ctx, c)
		if err == nil && resp.StatusCode == http.StatusNoContent {
			// OPERA answers 204 for an empty list on some config endpoints.
			resp.Body.Close()
		} else if err := decode(d.op, &body)(resp, err); err != nil {
			l.Error = err.Error()
		} else {
			hotel := ""
			if d.ownHotel {
				hotel = c.cfg.HotelID
			}
			l.Count, l.More, err = listCount(body, d.key, hotel)
			if err != nil {
				l.Error = fmt.Sprintf("%s: %v", d.op, err)
			}
		}
		out = append(out, l)
	}
	return out
}

// listCount counts the array under key; with hotel set, only its entries whose hotelId is hotel.
// totalResults, when sent and larger, is the full count of a paged list; hasMore without it means
// the count is a lower bound.
func listCount(body map[string]json.RawMessage, key, hotel string) (int, bool, error) {
	var items []struct {
		HotelID string `json:"hotelId"`
	}
	if raw, ok := body[key]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &items); err != nil {
			return 0, false, fmt.Errorf("%s is not a list: %w", key, err)
		}
	}
	n := len(items)
	if hotel != "" {
		n = 0
		for _, it := range items {
			if it.HotelID == hotel {
				n++
			}
		}
		return n, false, nil
	}
	var total int
	if raw, ok := body["totalResults"]; ok && json.Unmarshal(raw, &total) == nil && total > n {
		return total, false, nil
	}
	var more bool
	if raw, ok := body["hasMore"]; ok {
		_ = json.Unmarshal(raw, &more)
	}
	return n, more, nil
}

// eventFetchAll asks getEvent for every part of the event, so a saved answer (60b golden file)
// shows all the fields OPERA keeps.
var eventFetchAll = []evm.GetEventParamsFetchInstructions{
	evm.GetEventParamsFetchInstructionsEventDetails,
	evm.GetEventParamsFetchInstructionsNotes,
	evm.GetEventParamsFetchInstructionsRevenues,
	evm.GetEventParamsFetchInstructionsBlocksInfo,
	evm.GetEventParamsFetchInstructionsIndicators,
	evm.GetEventParamsFetchInstructionsMasterEventInfo,
	evm.GetEventParamsFetchInstructionsSubEventsInfo,
	evm.GetEventParamsFetchInstructionsAlternateEventsInfo,
	evm.GetEventParamsFetchInstructionsActualEventDetails,
}

// GetEventRaw reads one event (getEvent) as OPERA returns it.
func (c *Client) GetEventRaw(ctx context.Context, eventID string) (json.RawMessage, error) {
	var body json.RawMessage
	err := decode("getEvent", &body)(c.evm.GetEvent(ctx, c.cfg.HotelID, eventID, &evm.GetEventParams{FetchInstructions: &eventFetchAll}))
	return body, err
}

// GetEventResourcesRaw reads the resources (menus, items) booked on one event
// (getEventsResources) as OPERA returns them.
func (c *Client) GetEventResourcesRaw(ctx context.Context, eventID string) (json.RawMessage, error) {
	var body json.RawMessage
	err := decode("getEventsResources", &body)(c.evm.GetEventsResources(ctx, c.cfg.HotelID, &evm.GetEventsResourcesParams{EventIds: &[]string{eventID}}))
	return body, err
}
