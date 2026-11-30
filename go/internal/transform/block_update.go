package transform

import (
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/oxi"
)

// Block update (phase 19e, decisions.md 2026-10-31 and user decisions 2026-11-03): a block in
// the cloud whose export changed is updated in this order:
//  1. putBlockShift when the V5 start date moved (the length stays; a changed length is a
//     warning, the hotel changes it in OPERA Cloud);
//  2. putBlock with header fields only (blockDetails, reservationDetails), as Oracle's partial
//     "put Block (v1)" samples: profiles, owners, status and dates are not sent;
//  3. putBlockAllocation with the V5 grid, only while the block is in its start status: past
//     it OPERA Cloud stores the rooms but refuses reservations on them (UAT, EAS211125X), so a
//     changed grid is then a warning;
//  4. putBlockStatus when the cloud status is not the V5 one.

// CloudBlock is the block as getBlock returns it.
type CloudBlock struct {
	Start, End       string
	Status           string
	Name             string
	Market           string
	Source           string
	Currency         string
	CutOffDays       *int
	InventoryControl string
	RatePlans        []string
}

// BlockChangeBody is the putBlock body (blk.json blockToBeChanged).
type BlockChangeBody struct {
	Blocks []BlockChange `json:"blocks"`
}

// BlockChange is one blockInstructionType: the block's id and the header fields sent.
type BlockChange struct {
	BlockDetails           BlockChangeDetails `json:"blockDetails"`
	BlockIDList            []BlockIDRef       `json:"blockIdList"`
	HotelID                string             `json:"hotelId"`
	MarkAsRecentlyAccessed bool               `json:"markAsRecentlyAccessed"`
	ReservationDetails     BlockResDetails    `json:"reservationDetails"`
}

// BlockChangeDetails are the blockDetails a block update sends: no status, reservation type
// or dates (their own calls), no origin (set at the create), no currency (OPERA Cloud keeps
// the hotel's: UAT block 159564 was created with MYR and holds SGD; a difference is a warning).
type BlockChangeDetails struct {
	BlockCode    string             `json:"blockCode"`
	BlockName    string             `json:"blockName,omitempty"`
	MarketCode   *BlockMarket       `json:"marketCode,omitempty"`
	SourceOfSale *BlockSourceOfSale `json:"sourceOfSale,omitempty"`
}

// BlockShiftBody is the putBlockShift body, as Oracle's sample "put Block Shift Dates".
type BlockShiftBody struct {
	Criteria BlockShiftCriteria `json:"criteria"`
}

type BlockShiftCriteria struct {
	BlockID                          BlockIDRef `json:"blockId"`
	HotelID                          string     `json:"hotelId"`
	NewStartDate                     string     `json:"newStartDate"`
	OverrideEventsProcessingWarnings bool       `json:"overrideEventsProcessingWarnings"`
}

// BlockVersion is the version of a block kept in job step update: header, grid and V5 status,
// built without the business date.
type BlockVersion struct {
	Block  BlockList           `json:"block"`
	Grid   []BlockGridRoomType `json:"grid,omitempty"`
	Status string              `json:"status"`
}

// BlockVersionOf builds the version of a V5 allotment; nil when it does not transform.
func BlockVersionOf(x *oxi.Block, opt BlockOptions) *BlockVersion {
	opt.BusinessDate = ""
	body, ps := Block(x, opt)
	if body == nil || HasErrors(ps) {
		return nil
	}
	to, _ := body.Target()
	return &BlockVersion{Block: body.Blocks, Grid: body.Grid, Status: to}
}

// Target is the V5 status of the block and the reservation type that goes with it.
func (b *BlockBody) Target() (status, reservationType string) {
	if b.Next != nil {
		return b.Next.To, b.Next.ReservationType
	}
	d := b.Blocks.BlockInfo[0].Block.BlockDetails
	if d.BlockStatus != nil {
		status = d.BlockStatus.BookingStatus.Status.Code
	}
	if d.ReservationType != nil {
		reservationType = d.ReservationType.ReservationType
	}
	return status, reservationType
}

// StartStatus is the status the block was created in.
func (b *BlockBody) StartStatus() string {
	if b.Next != nil {
		return b.Next.From
	}
	s, _ := b.Target()
	return s
}

// BlockUpdatePlan is what one block update sends.
type BlockUpdatePlan struct {
	Shift  *BlockShiftBody // nil: the start date did not move
	Header BlockChangeBody
	// Grid is the V5 grid on the nights the block covers after the shift; it is sent only
	// while the block is in its start status (the caller checks the cloud status).
	Grid []BlockGridRoomType
	// Status is the status change; nil when the cloud has the V5 status.
	Status *BlockStatusChange
	// Start, End are the block's dates after the update (the cloud length kept).
	Start, End string
}

// BlockUpdate plans the update of a cloud block from its V5 version. businessDate: a block
// that started before it is not shifted.
func BlockUpdate(body *BlockBody, cloud CloudBlock, blockID, hotelID, businessDate string) (BlockUpdatePlan, []Problem) {
	var ps problems
	item := body.Blocks.BlockInfo[0].Block
	d := item.BlockDetails
	id := BlockIDRef{ID: blockID, IDContext: "OPERA", Type: "Block"}
	plan := BlockUpdatePlan{Start: cloud.Start, End: cloud.End}

	v5Start, v5End := d.TimeSpan.StartDate, d.TimeSpan.EndDate
	cloudNights, v5Nights := nightsBetween(cloud.Start, cloud.End), nightsBetween(v5Start, v5End)
	// An in-house block is sent from the business date (decisions.md 2026-11-30); the cloud block
	// started earlier (created before the business date moved, or with its V5 start before that
	// rule). Same start: only the nights from the business date are compared.
	inHouse := businessDate != "" && cloud.Start != "" && cloud.Start < businessDate && v5Start == businessDate
	if inHouse {
		cloudNights = nightsBetween(businessDate, cloud.End)
	}
	if v5Start != cloud.Start && v5Start != "" && cloud.Start != "" && !inHouse {
		switch {
		case businessDate != "" && cloud.Start < businessDate:
			ps.add(SeverityWarning, "BlockTimeSpan", v5Start, "block started on "+cloud.Start+", before the business date: not shifted to "+v5Start+"; change the dates in OPERA Cloud")
		case businessDate != "" && v5Start < businessDate:
			ps.add(SeverityWarning, "BlockTimeSpan", v5Start, "new start "+v5Start+" is before the business date "+businessDate+": not shifted; change the dates in OPERA Cloud")
		default:
			plan.Shift = &BlockShiftBody{BlockShiftCriteria{BlockID: id, HotelID: hotelID, NewStartDate: v5Start}}
			plan.Start = v5Start
			plan.End = addDays(v5Start, cloudNights)
		}
	}
	if v5Nights != cloudNights && cloudNights >= 0 {
		ps.add(SeverityWarning, "BlockTimeSpan", v5Start+".."+v5End, "block length changed in V5 ("+strconv.Itoa(cloudNights)+
			" nights in OPERA Cloud, "+strconv.Itoa(v5Nights)+" in V5): a block update does not change the length; change it in OPERA Cloud (the grid is sent for the cloud nights only)")
	}

	plan.Header = BlockChangeBody{Blocks: []BlockChange{{
		BlockDetails: BlockChangeDetails{BlockCode: d.BlockCode, BlockName: d.BlockName,
			MarketCode: d.MarketCode, SourceOfSale: d.SourceOfSale},
		BlockIDList:        []BlockIDRef{id},
		HotelID:            hotelID,
		ReservationDetails: item.ReservationDetails,
	}}}
	if d.CurrencyCode != "" && cloud.Currency != "" && !strings.EqualFold(d.CurrencyCode, cloud.Currency) {
		ps.add(SeverityWarning, "mfCurrencyCode", d.CurrencyCode, "block currency in OPERA Cloud is "+cloud.Currency+": a block update does not change it")
	}
	if item.BlockProfiles != nil || item.BlockOwners != nil {
		ps.add(SeverityWarning, "blockProfiles", "", "a block update does not send profiles or owners (OPERA Cloud would add them again): change them in OPERA Cloud")
	}

	plan.Grid = gridWithin(body.Grid, plan.Start, plan.End)

	to, rt := body.Target()
	if to != "" && !strings.EqualFold(to, cloud.Status) {
		if body.route.typeOf == nil {
			plan.Status = &BlockStatusChange{From: cloud.Status, To: to, ReservationType: rt}
		} else if c, err := body.route.change(cloud.Status, to, rt); err != nil {
			ps.add(SeverityError, "mfBookingStatus", to, err.Error())
		} else {
			plan.Status = c
		}
	}
	return plan, ps
}

// KeepDates turns the plan into one without the shift (OPERA Cloud refused it): the block
// keeps its cloud dates and the grid is cut to them.
func (p *BlockUpdatePlan) KeepDates(body *BlockBody, cloud CloudBlock) {
	p.Shift = nil
	p.Start, p.End = cloud.Start, cloud.End
	p.Grid = gridWithin(body.Grid, cloud.Start, cloud.End)
}

// gridWithin keeps the grid nights from start (inclusive) to end (exclusive).
func gridWithin(grid []BlockGridRoomType, start, end string) []BlockGridRoomType {
	var out []BlockGridRoomType
	for _, rt := range grid {
		k := BlockGridRoomType{RoomType: rt.RoomType}
		for _, gd := range rt.AllocationGridDates {
			g := BlockGridDates{Allocation: gd.Allocation}
			for _, n := range gd.RoomAllocationInfo {
				if n.Start >= start && (end == "" || n.Start < end) {
					g.RoomAllocationInfo = append(g.RoomAllocationInfo, n)
				}
			}
			if len(g.RoomAllocationInfo) > 0 {
				k.AllocationGridDates = append(k.AllocationGridDates, g)
			}
		}
		if len(k.AllocationGridDates) > 0 {
			out = append(out, k)
		}
	}
	return out
}

func nightsBetween(start, end string) int {
	s, err1 := time.Parse(time.DateOnly, start)
	e, err2 := time.Parse(time.DateOnly, end)
	if err1 != nil || err2 != nil {
		return -1
	}
	return int(e.Sub(s).Hours() / 24)
}

func addDays(date string, n int) string {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil || n < 0 {
		return ""
	}
	return t.AddDate(0, 0, n).Format(time.DateOnly)
}

// CheckBlockUpdate lists what the read-back lacks: the dates after the update, the status and
// the header fields sent.
func CheckBlockUpdate(plan BlockUpdatePlan, got CloudBlock) []string {
	var diff []string
	cmp := func(field, want, have string) {
		if want != "" && !strings.EqualFold(want, have) {
			diff = append(diff, field+" "+orNone(have)+", sent "+want)
		}
	}
	cmp("startDate", plan.Start, got.Start)
	cmp("endDate", plan.End, got.End)
	if plan.Status != nil {
		cmp("status", plan.Status.To, got.Status)
	}
	if len(plan.Header.Blocks) == 1 {
		h := plan.Header.Blocks[0]
		cmp("blockName", h.BlockDetails.BlockName, got.Name)
		if m := h.BlockDetails.MarketCode; m != nil {
			cmp("marketCode", m.MarketCode, got.Market)
		}
		if s := h.BlockDetails.SourceOfSale; s != nil {
			cmp("sourceCode", s.SourceCode.SourceCode, got.Source)
		}
		r := h.ReservationDetails
		cmp("inventoryControl", r.InventoryControl, got.InventoryControl)
		if r.CutOffDays != nil && (got.CutOffDays == nil || *got.CutOffDays != *r.CutOffDays) {
			have := "none"
			if got.CutOffDays != nil {
				have = strconv.Itoa(*got.CutOffDays)
			}
			diff = append(diff, "cutOffDays "+have+", sent "+strconv.Itoa(*r.CutOffDays))
		}
		var codes []string
		for _, rp := range r.RatePlanCode {
			codes = append(codes, rp.RatePlanCode)
		}
		if len(codes) > 0 && !sameSet(codes, got.RatePlans) {
			diff = append(diff, "rate plans "+orNone(strings.Join(got.RatePlans, ","))+", sent "+strings.Join(codes, ","))
		}
	}
	return diff
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
