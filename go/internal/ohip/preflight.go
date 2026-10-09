package ohip

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"oxi2ohip/internal/ohip/gen/blk"
	"oxi2ohip/internal/ohip/gen/inv"
)

// Pre-flight reads (docs/ohip-operations.md, "Pre-flight"). Both are GETs.

// BlockExists reports whether the hotel has a block with this code. An empty blockInfo is
// the "BlockInfo is empty" miss of the original tool (report, error 1).
// Operation getBlocks in docs/ohip-specs/property/v1/blk.json.
func (c *Client) BlockExists(ctx context.Context, code string) (bool, error) {
	op := "getBlocks"
	hotel, limit := c.cfg.HotelID, 20
	var body blk.BlockSummaries
	if err := decode(op, &body)(c.blk.GetBlocks(ctx, &blk.GetBlocksParams{BlockCode: &code, HotelId: &hotel, Limit: &limit})); err != nil {
		return false, err
	}
	if body.BlockSummaries == nil || body.BlockSummaries.BlockInfo == nil {
		return false, nil
	}
	// The search may match more loosely than the code; only an exact match in our hotel counts.
	for _, bi := range *body.BlockSummaries.BlockInfo {
		b := bi.Block
		if b == nil || b.BlockCode == nil || !strings.EqualFold(*b.BlockCode, code) {
			continue
		}
		if b.HotelId == nil || *b.HotelId == hotel {
			return true, nil
		}
	}
	return false, nil
}

// Availability holds the rooms still sellable per night (YYYY-MM-DD): for the whole house,
// and per cloud room type.
type Availability struct {
	House     map[string]int
	RoomTypes map[string]map[string]int // room type -> night -> rooms
}

// availabilityMaxDays: getInventoryStatistics "allows a time span of 62 days" (inv.json).
const availabilityMaxDays = 62

// The RoomsAvailabilitySummary report returns only a SequenceId unless these flags ask for
// the availability columns. Codes checked on UAT 2026-10-09: the house row has
// statCategoryCode HotelCode (statCode = hotel ID), room-type rows HotelRoomCode (statCode =
// room type); the figure is inventory code AvailableRooms. It counts up to the sell limit,
// overbooking included, which is what OPERA checks when a booking is made.
const (
	statHouse      = "HotelCode"
	statRoomType   = "HotelRoomCode"
	availableRooms = "AvailableRooms"
)

// GetAvailability returns the availability for the nights from..to (inclusive), asking in
// windows of at most 62 days. Operation getInventoryStatistics in inv.json.
func (c *Client) GetAvailability(ctx context.Context, from, to time.Time) (Availability, error) {
	out := Availability{House: map[string]int{}, RoomTypes: map[string]map[string]int{}}
	for start := from; !start.After(to); start = start.AddDate(0, 0, availabilityMaxDays) {
		end := start.AddDate(0, 0, availabilityMaxDays-1)
		if end.After(to) {
			end = to
		}
		if err := c.availabilityWindow(ctx, start, end, out); err != nil {
			return Availability{}, err
		}
	}
	return out, nil
}

func (c *Client) availabilityWindow(ctx context.Context, start, end time.Time, out Availability) error {
	op := fmt.Sprintf("getInventoryStatistics %s..%s", start.Format(time.DateOnly), end.Format(time.DateOnly))
	names := []inv.GetInventoryStatisticsParamsParameterName{inv.HouseAvailRoomsYN, inv.RoomAvailRoomsYN}
	values := []string{"Y", "Y"}
	params := &inv.GetInventoryStatisticsParams{
		ReportCode:     inv.RoomsAvailabilitySummary,
		DateRangeStart: openapi_types.Date{Time: start},
		DateRangeEnd:   openapi_types.Date{Time: end},
		ParameterName:  &names,
		ParameterValue: &values,
	}
	var body inv.InventoryStatistics
	if err := decode(op, &body)(c.inv.GetInventoryStatistics(ctx, c.cfg.HotelID, params)); err != nil {
		return err
	}
	for _, report := range body {
		if report.Statistics == nil {
			continue
		}
		for _, st := range *report.Statistics {
			if st.StatCategoryCode == nil || st.StatCode == nil || st.StatisticDate == nil {
				continue
			}
			var nights map[string]int
			switch *st.StatCategoryCode {
			case statHouse:
				if *st.StatCode != c.cfg.HotelID {
					continue
				}
				nights = out.House
			case statRoomType:
				if out.RoomTypes[*st.StatCode] == nil {
					out.RoomTypes[*st.StatCode] = map[string]int{}
				}
				nights = out.RoomTypes[*st.StatCode]
			default:
				continue
			}
			for _, day := range *st.StatisticDate {
				if day.StatisticDate == nil || day.Inventory == nil {
					continue
				}
				for _, n := range *day.Inventory {
					if n.Code != nil && *n.Code == availableRooms && n.Value != nil {
						nights[day.StatisticDate.Format(time.DateOnly)] = int(math.Round(float64(*n.Value)))
					}
				}
			}
		}
	}
	return nil
}
