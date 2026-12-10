package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"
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
	hits, err := c.FindBlocks(ctx, code)
	return len(hits) > 0, err
}

// BlockHit is one block found by code: its cloud ID ("?" when the answer shows none) and
// its current status code.
type BlockHit struct {
	ID     string
	Status string
	// Start and End are the block's dates (YYYY-MM-DD, "" when the answer has none); the records
	// resolved by hand compare them with V5 (phase 23c).
	Start, End string
}

// FindBlocks returns the hotel's blocks with exactly this code (the duplicate check before
// postBlock, and the status read of the status step; the caller treats several as an error).
// A block whose ID the answer does not show still counts, so it is never created twice.
// Operation getBlocks in docs/ohip-specs/property/v1/blk.json.
func (c *Client) FindBlocks(ctx context.Context, code string) ([]BlockHit, error) {
	op := "getBlocks"
	hotel, limit := c.cfg.HotelID, 20
	var body blk.BlockSummaries
	if err := decode(op, &body)(c.blk.GetBlocks(ctx, &blk.GetBlocksParams{BlockCode: &code, HotelId: &hotel, Limit: &limit})); err != nil {
		return nil, err
	}
	if body.BlockSummaries == nil || body.BlockSummaries.BlockInfo == nil {
		return nil, nil
	}
	var out []BlockHit
	// The search may match more loosely than the code; only an exact match in our hotel counts.
	for _, bi := range *body.BlockSummaries.BlockInfo {
		b := bi.Block
		if b == nil || b.BlockCode == nil || !strings.EqualFold(*b.BlockCode, code) {
			continue
		}
		if b.HotelId != nil && *b.HotelId != hotel {
			continue
		}
		id := blockID(bi.BlockIdList)
		if id == "" {
			id = "?"
		}
		h := BlockHit{ID: id}
		if b.BlockStatus != nil && b.BlockStatus.Status != nil && b.BlockStatus.Status.Code != nil {
			h.Status = *b.BlockStatus.Status.Code
		}
		if b.StartDate != nil {
			h.Start = b.StartDate.Format(time.DateOnly)
		}
		if b.EndDate != nil {
			h.End = b.EndDate.Format(time.DateOnly)
		}
		out = append(out, h)
	}
	return out, nil
}

// blockID picks the OPERA block ID (type Block) from a blockIdList.
func blockID(l *blk.BlockIdList) string {
	if l == nil {
		return ""
	}
	for _, u := range *l {
		if u.Id != nil && *u.Id != "" && (u.Type == nil || strings.EqualFold(*u.Type, "Block")) {
			return *u.Id
		}
	}
	return ""
}

// CreateBlock posts a block ({"blocks": {"blockInfo": [{"block": ...}]}}) and returns the new
// block ID from the Location header. Operation postBlock in blk.json.
func (c *Client) CreateBlock(ctx context.Context, body []byte) (string, error) {
	ctx = tagged(ctx, "postBlock", body, "")
	return created("postBlock")(c.blk.PostBlockWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// Availability holds the rooms still sellable per night (YYYY-MM-DD): for the whole house,
// and per cloud room type.
type Availability struct {
	House     map[string]int
	RoomTypes map[string]map[string]int // room type -> night -> rooms
	// Details are the other figures of each room type and night, read in the same call for the
	// availability balance (phase 20g2): what makes up AvailableRooms in OPERA Cloud.
	Details map[string]map[string]RoomNight
}

// RoomNight holds the inventory codes behind one room type's AvailableRooms on one night
// (checked on UAT 2026-11-09: AvailableRooms = SellLimitRooms − RoomsSold, the sell limit is
// PhysicalRooms − OutOfOrderRooms + OverBookingRooms, and RoomsSold includes BlkDeductNpu).
type RoomNight struct {
	Physical    int // PhysicalRooms
	OutOfOrder  int // OutOfOrderRooms
	Overbooking int // OverBookingRooms
	BlockNPU    int // BlkDeductNpu: rooms of deducting blocks not picked up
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

// detailCodes are the inventory codes stored in RoomNight.
var detailCodes = map[string]func(*RoomNight) *int{
	"PhysicalRooms":    func(r *RoomNight) *int { return &r.Physical },
	"OutOfOrderRooms":  func(r *RoomNight) *int { return &r.OutOfOrder },
	"OverBookingRooms": func(r *RoomNight) *int { return &r.Overbooking },
	"BlkDeductNpu":     func(r *RoomNight) *int { return &r.BlockNPU },
}

// GetAvailability returns the availability for the nights from..to (inclusive), asking in
// windows of at most 62 days. Operation getInventoryStatistics in inv.json.
func (c *Client) GetAvailability(ctx context.Context, from, to time.Time) (Availability, error) {
	out := Availability{House: map[string]int{}, RoomTypes: map[string]map[string]int{}, Details: map[string]map[string]RoomNight{}}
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
	names := []inv.GetInventoryStatisticsParamsParameterName{inv.HouseAvailRoomsYN, inv.RoomAvailRoomsYN,
		inv.RoomPhysicalRoomsYN, inv.RoomOOOYN, inv.RoomOverBookingYN, inv.RoomBlkDeductNpuYN}
	values := []string{"Y", "Y", "Y", "Y", "Y", "Y"}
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
			var details map[string]RoomNight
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
				if out.Details[*st.StatCode] == nil {
					out.Details[*st.StatCode] = map[string]RoomNight{}
				}
				details = out.Details[*st.StatCode]
			default:
				continue
			}
			for _, day := range *st.StatisticDate {
				if day.StatisticDate == nil || day.Inventory == nil {
					continue
				}
				night := day.StatisticDate.Format(time.DateOnly)
				var d RoomNight
				for _, n := range *day.Inventory {
					if n.Code == nil || n.Value == nil {
						continue
					}
					v := int(math.Round(float64(*n.Value)))
					if *n.Code == availableRooms {
						nights[night] = v
					} else if f, ok := detailCodes[*n.Code]; ok {
						*f(&d) = v
					}
				}
				if details != nil {
					details[night] = d
				}
			}
		}
	}
	return nil
}

// ChangeBlockStatus moves a block from one status to the next ({"changeBlockStatus":
// {hotelId, blockId, currentBlockStatus, newBlockStatus, reservationType}}). Operation
// putBlockStatus in blk.json; OPERA allows only forward moves (e.g. INQ to DEF).
// A hop is not repeated after a lost answer (NoRepeat, phase 32l): the caller reads the
// block's status before the next hop.
func (c *Client) ChangeBlockStatus(ctx context.Context, blockID string, body []byte) error {
	ctx = tagged(ctx, "putBlockStatus", body, blockID)
	const op = "putBlockStatus"
	ctx = NoRepeat(ctx)
	resp, err := c.blk.PutBlockStatusWithBody(ctx, c.cfg.HotelID, blockID, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(b)}
	}
	return nil
}

// SetBlockAllocation sets a block's room grid ({"criteria": {hotelId, blockId,
// allocationRoomTypes, genericRoomType}}). Operation putBlockAllocation in blk.json; checked
// on UAT: postBlock stores the block header only (2026-10-20), and the grid is applied only
// with allocation "INITIAL" (2026-10-22). The whole request is refused when one night does
// not fit the house ("No rooms available at ROOM TYPE level").
func (c *Client) SetBlockAllocation(ctx context.Context, blockID string, body []byte) error {
	ctx = tagged(ctx, "putBlockAllocation", body, blockID)
	const op = "putBlockAllocation"
	resp, err := c.blk.PutBlockAllocationWithBody(ctx, c.cfg.HotelID, blockID, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(b)}
	}
	return nil
}

// blockAvailabilityMaxNights: one getBlockAvailability read covers at most this many nights
// (a conservative window; longer grids are read in parts).
const blockAvailabilityMaxNights = 14

// BlockInventory reads the rooms a block still holds per room type and night (YYYY-MM-DD)
// from arrival for the given nights: getBlockAvailability roomInfo[].inventory. A room type
// without inventory on a night counts as 0. Used to read the grid back after
// putBlockAllocation, whose success answer does not prove the grid was stored.
func (c *Client) BlockInventory(ctx context.Context, blockID string, arrival time.Time, nights int) (map[string]map[string]int, error) {
	out := map[string]map[string]int{}
	for done := 0; done < nights; done += blockAvailabilityMaxNights {
		n := min(blockAvailabilityMaxNights, nights-done)
		start := openapi_types.Date{Time: arrival.AddDate(0, 0, done)}
		one, roomTypes := 1, 50
		var resp struct {
			BlockAvailability struct {
				BlockAvailability []struct {
					StayDate string `json:"stayDate"`
					RoomInfo []struct {
						RoomType  string `json:"roomType"`
						Inventory *int   `json:"inventory"`
					} `json:"roomInfo"`
				} `json:"blockAvailability"`
			} `json:"blockAvailability"`
		}
		params := &blk.GetBlockAvailabilityParams{ArrivalDate: &start, Nights: &n, Adults: &one, Rooms: &one, RoomTypeCount: &roomTypes}
		if err := decode("getBlockAvailability", &resp)(c.blk.GetBlockAvailability(ctx, c.cfg.HotelID, blockID, params)); err != nil {
			return nil, err
		}
		for _, d := range resp.BlockAvailability.BlockAvailability {
			for _, r := range d.RoomInfo {
				if out[r.RoomType] == nil {
					out[r.RoomType] = map[string]int{}
				}
				if r.Inventory != nil {
					out[r.RoomType][d.StayDate[:min(len(d.StayDate), 10)]] = *r.Inventory
				}
			}
		}
	}
	return out, nil
}

// BlockGrid reads the rooms of a block's grids for the given allocation criteria (getBlock
// roomAllocationCriteria, e.g. "Initial", "Pickup"): criteria -> room type -> night
// (YYYY-MM-DD) -> rooms, all occupancies summed; a night without a figure is absent. Phase 59j:
// a shorter block checks the nights it loses for rooms and picked-up reservations (the read of
// the UAT probes, decisions.md 2026-12-10). 14 nights per call, as the other block reads.
func (c *Client) BlockGrid(ctx context.Context, blockID string, arrival time.Time, nights int, criteria ...string) (map[string]map[string]map[string]int, error) {
	out := map[string]map[string]map[string]int{}
	for _, k := range criteria {
		out[k] = map[string]map[string]int{}
	}
	if len(criteria) == 0 {
		return out, nil
	}
	crit := make([]blk.GetBlockParamsRoomAllocationCriteria, len(criteria))
	for i, k := range criteria {
		crit[i] = blk.GetBlockParamsRoomAllocationCriteria(k)
	}
	for done := 0; done < nights; done += blockAvailabilityMaxNights {
		n := float32(min(blockAvailabilityMaxNights, nights-done))
		start := openapi_types.Date{Time: arrival.AddDate(0, 0, done)}
		var resp struct {
			Blocks struct {
				BlockInfo []struct {
					Block struct {
						RoomAllocations struct {
							RoomAllocationType []struct {
								Allocation         string `json:"allocation"`
								RoomAllocationInfo []struct {
									StayDate        string `json:"stayDate"`
									RoomGridDetails []struct {
										RoomType  string `json:"roomType"`
										Inventory *struct {
											OnePerson   int `json:"onePerson"`
											TwoPerson   int `json:"twoPerson"`
											ThreePerson int `json:"threePerson"`
											FourPerson  int `json:"fourPerson"`
										} `json:"inventory"`
									} `json:"roomGridDetails"`
								} `json:"roomAllocationInfo"`
							} `json:"roomAllocationType"`
						} `json:"roomAllocations"`
					} `json:"block"`
				} `json:"blockInfo"`
			} `json:"blocks"`
		}
		fetch := []blk.GetBlockParamsFetchInstructions{blk.GetBlockParamsFetchInstructionsBlock, blk.GetBlockParamsFetchInstructionsRateGrid}
		yes, no := true, false
		params := &blk.GetBlockParams{FetchInstructions: &fetch, FetchAllocatedRoomTypes: &yes, RoomAllocationCriteria: &crit,
			StartDate: &start, NumberOfDays: &n, MarkAsRecentlyAccessed: &no}
		if err := decode("getBlock", &resp)(c.blk.GetBlock(ctx, c.cfg.HotelID, blockID, params)); err != nil {
			return nil, err
		}
		for _, bi := range resp.Blocks.BlockInfo {
			for _, t := range bi.Block.RoomAllocations.RoomAllocationType {
				var key string
				for _, k := range criteria {
					if strings.EqualFold(k, t.Allocation) {
						key = k
					}
				}
				if key == "" {
					continue
				}
				for _, d := range t.RoomAllocationInfo {
					for _, g := range d.RoomGridDetails {
						if g.Inventory == nil {
							continue
						}
						if out[key][g.RoomType] == nil {
							out[key][g.RoomType] = map[string]int{}
						}
						inv := g.Inventory
						out[key][g.RoomType][d.StayDate[:min(len(d.StayDate), 10)]] = inv.OnePerson + inv.TwoPerson + inv.ThreePerson + inv.FourPerson
					}
				}
			}
		}
	}
	return out, nil
}

// BlockRate is the 1-4 person rate of one night of a block's Rates grid.
type BlockRate [4]float64

// BlockRates reads the block's Rates grid: room type -> night (YYYY-MM-DD) -> rates. getBlock
// with fetchInstructions RateGrid and roomAllocationCriteria Rates (OPERA-Cloud-Block-Setup-
// Cases.md D2), 14 nights per call as the availability read. It is the read-back of the grid
// rates: a putBlockAllocation that drops them still answers 200 (UAT 164413, 164611).
func (c *Client) BlockRates(ctx context.Context, blockID string, arrival time.Time, nights int) (map[string]map[string]BlockRate, error) {
	out := map[string]map[string]BlockRate{}
	for done := 0; done < nights; done += blockAvailabilityMaxNights {
		n := float32(min(blockAvailabilityMaxNights, nights-done))
		start := openapi_types.Date{Time: arrival.AddDate(0, 0, done)}
		var resp struct {
			Blocks struct {
				BlockInfo []struct {
					Block struct {
						RoomAllocations struct {
							RoomAllocationType []struct {
								Allocation         string `json:"allocation"`
								RoomAllocationInfo []struct {
									StayDate        string `json:"stayDate"`
									RoomGridDetails []struct {
										RoomType string `json:"roomType"`
										Rate     *struct {
											OnePerson   float64 `json:"onePerson"`
											TwoPerson   float64 `json:"twoPerson"`
											ThreePerson float64 `json:"threePerson"`
											FourPerson  float64 `json:"fourPerson"`
										} `json:"rate"`
									} `json:"roomGridDetails"`
								} `json:"roomAllocationInfo"`
							} `json:"roomAllocationType"`
						} `json:"roomAllocations"`
					} `json:"block"`
				} `json:"blockInfo"`
			} `json:"blocks"`
		}
		fetch := []blk.GetBlockParamsFetchInstructions{blk.GetBlockParamsFetchInstructionsBlock, blk.GetBlockParamsFetchInstructionsRateGrid}
		crit := []blk.GetBlockParamsRoomAllocationCriteria{"Rates"}
		yes, no := true, false
		params := &blk.GetBlockParams{FetchInstructions: &fetch, FetchAllocatedRoomTypes: &yes, RoomAllocationCriteria: &crit,
			StartDate: &start, NumberOfDays: &n, MarkAsRecentlyAccessed: &no}
		if err := decode("getBlock", &resp)(c.blk.GetBlock(ctx, c.cfg.HotelID, blockID, params)); err != nil {
			return nil, err
		}
		for _, bi := range resp.Blocks.BlockInfo {
			for _, t := range bi.Block.RoomAllocations.RoomAllocationType {
				if !strings.EqualFold(t.Allocation, "Rates") {
					continue
				}
				for _, d := range t.RoomAllocationInfo {
					for _, g := range d.RoomGridDetails {
						if g.Rate == nil {
							continue
						}
						if out[g.RoomType] == nil {
							out[g.RoomType] = map[string]BlockRate{}
						}
						out[g.RoomType][d.StayDate[:min(len(d.StayDate), 10)]] = BlockRate{g.Rate.OnePerson, g.Rate.TwoPerson, g.Rate.ThreePerson, g.Rate.FourPerson}
					}
				}
			}
		}
	}
	return out, nil
}
