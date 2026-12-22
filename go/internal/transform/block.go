package transform

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/oxi"
)

// Block transformer (phase 8d, decisions.md 2026-10-20): one V5 allotment becomes one
// postBlock body (blk.json block → blocksType.blockInfo[].block = blockType). Field names
// were checked against docs/ohip-specs/property/v1/blk.json.

// Mapping files used by the block transformer.
const (
	mapBlockStatus = "BlockStatusMapping"
	mapBlockResv   = "ReservationTypeToBlockStatus" // block status -> reservation type (TBLK, DBLK)
	mapBlockOwner  = "BlockOwnerCodesMapping"
)

// gridAllocation: the grid is sent as allotted rooms; the linked reservations pick up. UAT
// answered success to the spec spelling "Initial" but stored nothing; "INITIAL" is applied
// (2026-10-22).
const gridAllocation = "INITIAL"

// gridRatesAllocation: the V5 grid rates go in their own RATES group, one entry per night that
// has a rate, before the INITIAL rooms (Oracle's B2.2/B3.2 body). Rates inside the INITIAL
// night were answered 200 and dropped on UAT, with and without a rate code (blocks 159564,
// 164413, 164611); the RATES group stored them (164611: 150/170, 2026-11-24). The INITIAL night
// keeps every key of the user's working request (cutoffDate null when V5 has none) and an empty
// rate {} (decisions.md 2026-11-24).
const gridRatesAllocation = "RATES"

// gridActualAllocation opens rooms for pickup on a block past its start status (phase 59j,
// decisions.md 2026-12-10, Oracle's "put Block Allocation - Open for Pickup"): after an INITIAL
// grid alone OPERA showed the rooms but refused reservations on them (BLK01054), also minutes
// later; after the same nights as ACTUAL they were picked up (UAT HRSSG 168573). ACTUAL alone
// opens a night too (UAT HRSSG 173629, 2026-12-22: 8481297 picked up; its Initial grid stays 0).
const gridActualAllocation = "ACTUAL"

// DefaultStartStatus: OPERA Cloud creates a block only in a starting status (UAT refused DEF
// with BLK01122, accepted INQ); the block is then moved to its V5 status with putBlockStatus
// (decisions.md 2026-10-20).
const DefaultStartStatus = "INQ"

// BlockOptions configure the block transformer.
type BlockOptions struct {
	Resolver Resolver
	HotelID  string
	// BusinessDate (YYYY-MM-DD): a block whose last night is before it is not migrated.
	// "" = no check (offline).
	BusinessDate string
	// ProfileID gives the cloud profile ID for a V5 profile ID. Nil: {{profile:<v5 id>}}.
	ProfileID func(v5 string) string
	// StartStatus is the cloud status a new block is created in; "" = DefaultStartStatus.
	StartStatus string
}

type BlockBody struct {
	Blocks BlockList `json:"blocks"`
	// Next is the status change sent after the create (putBlockStatus); nil when the block
	// is created in its V5 status already. Not part of the create body.
	Next *BlockStatusChange `json:"-"`
	// Grid is the room grid, sent with putBlockAllocation after the create: postBlock ignores
	// roomAllocations (UAT 2026-10-21). Room types sorted, nights sorted. Not part of the
	// create body.
	Grid []BlockGridRoomType `json:"-"`
	// route plans a status change from the status a cloud block has (block update).
	route statusRoute
}

// BlockGridRequest is the putBlockAllocation body (blk.json setBlockAllocation).
type BlockGridRequest struct {
	Criteria BlockGridCriteria `json:"criteria"`
}

type BlockGridCriteria struct {
	AllocationRoomTypes []BlockGridRoomType `json:"allocationRoomTypes"`
	BlockID             BlockIDRef          `json:"blockId"`
	GenericRoomType     bool                `json:"genericRoomType"`
	HotelID             string              `json:"hotelId"`
}

// BlockIDRef is the block ID with its context, as in a grid request that works on OPERA Cloud.
type BlockIDRef struct {
	ID        string `json:"id"`
	IDContext string `json:"idContext"`
	Type      string `json:"type"`
}

type BlockGridRoomType struct {
	AllocationGridDates []BlockGridDates `json:"allocationGridDates"`
	RoomType            string           `json:"roomType"`
}

type BlockGridDates struct {
	Allocation         string           `json:"allocation"`
	RoomAllocationInfo []BlockGridNight `json:"roomAllocationInfo"`
}

// BlockGridNight is one night of one room type (start = end).
// BlockGridNight is one night of one room type. In the INITIAL group it carries the rooms and an
// empty rate {}; in the RATES group the rates and an inventory of forceOverbook only.
type BlockGridNight struct {
	End       string             `json:"end"`
	Inventory BlockGridInventory `json:"inventory"`
	Rate      BlockGridRate      `json:"rate"`
	Start     string             `json:"start"`
}

// BlockGridInventory: V5 allots rooms, not occupancies, so they are one-person rooms. No
// overbooking: a night the house cannot hold is refused (decisions.md 2026-10-22).
type BlockGridInventory struct {
	CutoffDate    string `json:"-"` // sent as cutoffDate, null when empty (MarshalJSON)
	ForceOverbook bool   `json:"forceOverbook"`
	FourPerson    int    `json:"fourPerson"`
	OnePerson     int    `json:"onePerson"`
	ThreePerson   int    `json:"threePerson"`
	TwoPerson     int    `json:"twoPerson"`
	// ratesOnly: a RATES group night carries no rooms, only forceOverbook (Oracle's B2.2).
	ratesOnly bool
	// actual: an ACTUAL night sends forceOverbook and onePerson, as Oracle's "Open for Pickup".
	actual bool
}

// MarshalJSON keeps the cutoffDate key of an INITIAL night: the V5 date, or null when there is
// none (user's rule: every key of the working request is sent). A RATES night sends
// forceOverbook only, as the body proven on UAT.
func (i BlockGridInventory) MarshalJSON() ([]byte, error) {
	if i.ratesOnly {
		return json.Marshal(struct {
			ForceOverbook bool `json:"forceOverbook"`
		}{i.ForceOverbook})
	}
	if i.actual {
		return json.Marshal(struct {
			ForceOverbook bool `json:"forceOverbook"`
			OnePerson     int  `json:"onePerson"`
		}{i.ForceOverbook, i.OnePerson})
	}
	var cutoff *string
	if i.CutoffDate != "" {
		cutoff = &i.CutoffDate
	}
	// Keys in sorted order, as every JSON body of the tool.
	return json.Marshal(struct {
		CutoffDate    *string `json:"cutoffDate"`
		ForceOverbook bool    `json:"forceOverbook"`
		FourPerson    int     `json:"fourPerson"`
		OnePerson     int     `json:"onePerson"`
		ThreePerson   int     `json:"threePerson"`
		TwoPerson     int     `json:"twoPerson"`
	}{cutoff, i.ForceOverbook, i.FourPerson, i.OnePerson, i.ThreePerson, i.TwoPerson})
}

// GridRequest builds the putBlockAllocation body for the created block.
func (b *BlockBody) GridRequest(hotelID, blockID string) BlockGridRequest {
	return BlockGridRequest{BlockGridCriteria{
		AllocationRoomTypes: b.Grid, BlockID: BlockIDRef{ID: blockID, IDContext: "OPERA", Type: "Block"},
		HotelID: hotelID,
	}}
}

// ActualGrid is grid with its INITIAL groups sent as ACTUAL and the RATES groups kept (phase
// 59j: the second call for the nights a block past its start status gains; the only one that
// OPERA takes where it refuses INITIAL, phase 61c).
func ActualGrid(grid []BlockGridRoomType) []BlockGridRoomType {
	var out []BlockGridRoomType
	for _, rt := range grid {
		k := BlockGridRoomType{RoomType: rt.RoomType}
		for _, gd := range rt.AllocationGridDates {
			g := BlockGridDates{Allocation: gd.Allocation, RoomAllocationInfo: append([]BlockGridNight(nil), gd.RoomAllocationInfo...)}
			if g.Allocation == gridAllocation {
				g.Allocation = gridActualAllocation
				for i := range g.RoomAllocationInfo {
					n := &g.RoomAllocationInfo[i]
					n.Inventory = BlockGridInventory{ForceOverbook: n.Inventory.ForceOverbook, OnePerson: n.Inventory.OnePerson, actual: true}
				}
			}
			k.AllocationGridDates = append(k.AllocationGridDates, g)
		}
		out = append(out, k)
	}
	return out
}

// ZeroGrid is an INITIAL grid of 0 rooms on the given nights of each room type: room type ->
// nights (phase 59j: a shorter block first gives up the rooms of the nights it loses). ActualGrid
// turns it into ACTUAL.
func ZeroGrid(nights map[string][]string) []BlockGridRoomType {
	var out []BlockGridRoomType
	types := make([]string, 0, len(nights))
	for rt := range nights {
		types = append(types, rt)
	}
	sort.Strings(types)
	for _, rt := range types {
		ds := append([]string(nil), nights[rt]...)
		sort.Strings(ds)
		g := BlockGridDates{Allocation: gridAllocation}
		for _, d := range ds {
			g.RoomAllocationInfo = append(g.RoomAllocationInfo, BlockGridNight{Start: d, End: d})
		}
		out = append(out, BlockGridRoomType{RoomType: rt, AllocationGridDates: []BlockGridDates{g}})
	}
	return out
}

// GridRooms returns the rooms the grid allots: room type -> night -> rooms.
func (b *BlockBody) GridRooms() map[string]map[string]int {
	out := map[string]map[string]int{}
	for _, rt := range b.Grid {
		for _, d := range rt.AllocationGridDates {
			if d.Allocation != gridAllocation {
				continue // the RATES group holds no rooms
			}
			for _, n := range d.RoomAllocationInfo {
				if out[rt.RoomType] == nil {
					out[rt.RoomType] = map[string]int{}
				}
				inv := n.Inventory
				out[rt.RoomType][n.Start] += inv.OnePerson + inv.TwoPerson + inv.ThreePerson + inv.FourPerson
			}
		}
	}
	return out
}

// BlockStatusChange moves a new block from its start status to its V5 status.
type BlockStatusChange struct {
	From            string
	To              string
	ReservationType string // of the last hop, To
	// Via are the statuses entered on the way, before To (phase 28a; none = one hop).
	Via []BlockStatusHop
}

// BlockStatusRequest is the putBlockStatus body (blk.json blocksStatus.changeBlockStatus).
type BlockStatusRequest struct {
	ChangeBlockStatus ChangeBlockStatus `json:"changeBlockStatus"`
}

type ChangeBlockStatus struct {
	BlockID            IDRef  `json:"blockId"`
	CurrentBlockStatus string `json:"currentBlockStatus"`
	HotelID            string `json:"hotelId"`
	NewBlockStatus     string `json:"newBlockStatus"`
	ReservationType    string `json:"reservationType,omitempty"`
}

// StatusRequest builds the putBlockStatus body for a block whose current status is from.
func (c BlockStatusChange) StatusRequest(hotelID, blockID, from string) BlockStatusRequest {
	return BlockStatusRequest{ChangeBlockStatus{
		BlockID: IDRef{ID: blockID, Type: "Block"}, CurrentBlockStatus: from, HotelID: hotelID,
		NewBlockStatus: c.To, ReservationType: c.ReservationType,
	}}
}

type BlockList struct {
	BlockInfo []BlockInfo `json:"blockInfo"`
}

type BlockInfo struct {
	Block BlockItem `json:"block"`
}

type BlockItem struct {
	BlockDetails       BlockDetails    `json:"blockDetails"`
	BlockOwners        *BlockOwners    `json:"blockOwners,omitempty"`
	BlockProfiles      *BlockProfiles  `json:"blockProfiles,omitempty"`
	HotelID            string          `json:"hotelId"`
	ReservationDetails BlockResDetails `json:"reservationDetails"`
}

type BlockDetails struct {
	BlockCode       string             `json:"blockCode"`
	BlockName       string             `json:"blockName,omitempty"`
	BlockOrigin     string             `json:"blockOrigin"`
	BlockStatus     *BlockStatus       `json:"blockStatus,omitempty"`
	CurrencyCode    string             `json:"currencyCode,omitempty"`
	MarketCode      *BlockMarket       `json:"marketCode,omitempty"`
	ReservationType *BlockResvType     `json:"reservationType,omitempty"`
	SourceOfSale    *BlockSourceOfSale `json:"sourceOfSale,omitempty"`
	TimeSpan        DateSpan           `json:"timeSpan"`
}

type BlockStatus struct {
	BookingStatus BookingStatus `json:"bookingStatus"`
}

type BookingStatus struct {
	Status CodeRef `json:"status"`
}

type CodeRef struct {
	Code string `json:"code"`
}

type BlockMarket struct {
	MarketCode string `json:"marketCode"`
}

type BlockResvType struct {
	ReservationType string `json:"reservationType"`
}

type BlockSourceOfSale struct {
	SourceCode BlockSourceCode `json:"sourceCode"`
}

type BlockSourceCode struct {
	SourceCode string `json:"sourceCode"`
}

// DateSpan is timeSpanType with dates only (startDate = arrival, endDate = departure).
type DateSpan struct {
	EndDate   string `json:"endDate"`
	StartDate string `json:"startDate"`
}

type BlockOwners struct {
	Owner []BlockOwner `json:"owner"`
}

// BlockOwner: UAT answers HTTP 500 to an owner without ownership (checked 2026-10-20).
type BlockOwner struct {
	Hotel     CodeRef `json:"hotel"`
	OwnerCode string  `json:"ownerCode"`
	Ownership string  `json:"ownership"`
	Primary   bool    `json:"primary"`
}

type BlockProfiles struct {
	BlockProfile []BlockProfile `json:"blockProfile"`
}

// BlockProfile: UAT answers HTTP 500 to two profiles that are not primary; the first profile
// of each type is sent as primary (checked 2026-10-20).
type BlockProfile struct {
	BlockProfileType string  `json:"blockProfileType"`
	Primary          bool    `json:"primary"`
	ProfileIDList    []IDRef `json:"profileIdList"`
}

type BlockResDetails struct {
	CutOffDays       *int            `json:"cutOffDays,omitempty"`
	InventoryControl string          `json:"inventoryControl"`
	RatePlanCode     []BlockRatePlan `json:"ratePlanCode,omitempty"`
}

type BlockRatePlan struct {
	Primary      bool   `json:"primary"`
	RatePlanCode string `json:"ratePlanCode"`
}

// BlockGridRate: the rates V5 gives (0 and empty are no rate and left out); {} in an INITIAL
// night.
type BlockGridRate struct {
	FourPerson  *Money `json:"fourPerson,omitempty"`
	OnePerson   *Money `json:"onePerson,omitempty"`
	ThreePerson *Money `json:"threePerson,omitempty"`
	TwoPerson   *Money `json:"twoPerson,omitempty"`
}

// GridRates returns the rates the RATES group sends: room type -> night -> 1-4 person rate (nil:
// not sent), for the read-back.
func (b *BlockBody) GridRates() map[string]map[string][4]*float64 {
	out := map[string]map[string][4]*float64{}
	for _, rt := range b.Grid {
		for _, d := range rt.AllocationGridDates {
			if d.Allocation != gridRatesAllocation {
				continue
			}
			for _, n := range d.RoomAllocationInfo {
				if out[rt.RoomType] == nil {
					out[rt.RoomType] = map[string][4]*float64{}
				}
				var r [4]*float64
				for i, m := range []*Money{n.Rate.OnePerson, n.Rate.TwoPerson, n.Rate.ThreePerson, n.Rate.FourPerson} {
					if m != nil {
						v := float64(*m)
						r[i] = &v
					}
				}
				out[rt.RoomType][n.Start] = r
			}
		}
	}
	return out
}

// blockProfileTypes: V5 profile type -> blk.json blockProfileTypeType.
var blockProfileTypes = map[string]string{
	"GROUP": "Group", "TRAVEL": "Agent", "CORPORATE": "Company", "SOURCE": "Source", "WHOLESALER": "Source",
}

// BlockPlaceholder stands for the cloud ID of a block created in the same run.
func BlockPlaceholder(code string) string { return "{{block:" + code + "}}" }

// BlockProfileType returns the blk.json blockProfileType of a V5 profile type; ok is false
// for a type that cannot be attached to a block (a guest).
func BlockProfileType(v5Type string) (string, bool) {
	t, ok := blockProfileTypes[strings.ToUpper(trim(v5Type))]
	return t, ok
}

// BlockCode is the V5 block code (inventoryBlockGroupingCode), trimmed.
func BlockCode(x *oxi.Block) string { return trim(x.Code) }

// Block builds the postBlock body for one V5 allotment. Values that cannot be converted are
// problems and are left out, never sent empty. The body is nil when there is nothing to post:
// no code or dates (errors), or the block ended before the business date (warning).
func Block(x *oxi.Block, opt BlockOptions) (*BlockBody, []Problem) {
	b := &builder{res: opt.Resolver}
	code := BlockCode(x)
	if code == "" {
		b.ps.add(SeverityError, "inventoryBlockGroupingCode", "", "block has no code")
		return nil, b.ps
	}
	if x.TimeSpan == nil {
		b.ps.add(SeverityError, "BlockTimeSpan", "", "block has no dates")
		return nil, b.ps
	}
	// 0 days: a V5 header-only block for a day use (decisions.md 2026-11-18), posted with
	// startDate = endDate and past only when its one day is before the business date.
	start, nights, ok := b.spanMin("BlockTimeSpan", x.TimeSpan, 0)
	if !ok {
		return nil, b.ps
	}
	zeroDay := nights == 0
	last := start.AddDate(0, 0, max(nights-1, 0)).Format(time.DateOnly)
	if opt.BusinessDate != "" && last < opt.BusinessDate {
		b.ps.add(SeverityWarning, "BlockTimeSpan", "", "block ended on "+last+", before the business date "+opt.BusinessDate+": not migrated")
		return nil, b.ps
	}
	// Checked before anything else is resolved: a cancelled block needs no reservation type
	// and no path, since nothing is sent for it.
	if why, skip := BlockSkipped(x, opt); skip {
		b.ps.add(SeverityWarning, "mfBookingStatus", trim(x.BookingStatus), why)
		return nil, b.ps
	}
	// V5 marks a block cancelled, lost or refused with inventoryBlockStatusType CANCEL (phase
	// 59g sample): a mapping that sends its status to an active cloud status would post or
	// update it as active.
	if strings.EqualFold(trim(x.StatusType), "CANCEL") {
		if status, typ := blockStatusType(x, opt); typ != "" {
			b.ps.add(SeverityError, "mfBookingStatus", trim(x.BookingStatus), "V5 sends the block cancelled (inventoryBlockStatusType CANCEL) but its status maps to "+
				status+", a "+typ+" status in OPERA Cloud; map it in BlockStatusMapping to a Cancel, Lost or Refused status")
		}
	}
	// An in-house block (started before the business date, still running on it) starts on the
	// business date and keeps its V5 end, like an in-house reservation (decisions.md 2026-11-30).
	end := start.AddDate(0, 0, nights)
	if opt.BusinessDate != "" && start.Format(time.DateOnly) < opt.BusinessDate {
		if bd, err := time.Parse(time.DateOnly, opt.BusinessDate); err == nil {
			b.ps.add(SeverityWarning, "BlockTimeSpan", start.Format(time.DateOnly), "in-house block: starts on the business date "+opt.BusinessDate+" (V5 start "+start.Format(time.DateOnly)+"), end "+end.Format(time.DateOnly)+" kept")
			start = bd
		}
	}
	// The block type follows V5 (decisions.md 2026-10-22); no type means OPERA's default.
	inventory := "NonElastic"
	switch t := strings.ToUpper(trim(x.BlockType)); t {
	case "", "NONELASTIC":
	case "ELASTIC":
		inventory = "Elastic"
	default:
		b.ps.add(SeverityError, "@mfBlockType", t, "block type not supported (NONELASTIC or ELASTIC)")
	}
	if s := trim(x.SubAllotment); s != "" && s != "0" {
		b.ps.add(SeverityError, "@subAllotment", s, "sub-blocks are not supported")
	}

	status := b.code(mapBlockStatus, "mfBookingStatus", x.BookingStatus, SeverityError)
	startStatus := opt.StartStatus
	if startStatus == "" {
		startStatus = DefaultStartStatus
	}
	d := BlockDetails{
		BlockCode:    code,
		BlockName:    b.blockName(x.Name),
		BlockOrigin:  "PMS",
		CurrencyCode: trim(x.CurrencyCode),
		TimeSpan:     DateSpan{StartDate: start.Format(time.DateOnly), EndDate: end.Format(time.DateOnly)},
	}
	if trim(x.BookingStatus) == "" {
		b.ps.add(SeverityError, "mfBookingStatus", "", "block has no status")
	}
	var next *BlockStatusChange
	var route statusRoute
	if status != "" {
		// Created in the start status with its reservation type, then moved to the V5 status.
		// The reservation type follows the block status in OPERA Cloud (DEF -> DBLK).
		d.BlockStatus = &BlockStatus{BookingStatus{Status: CodeRef{Code: startStatus}}}
		if rt := b.code(mapBlockResv, "@startStatus", startStatus, SeverityError); rt != "" {
			d.ReservationType = &BlockResvType{ReservationType: rt}
		}
		rt := b.code(mapBlockResv, "mfBookingStatus", x.BookingStatus, SeverityError)
		if v5 := trim(x.ReservationType); rt != "" && v5 != "" && !strings.EqualFold(v5, rt) {
			b.ps.add(SeverityWarning, "mfReservationType", v5, "V5 reservation type differs from the one of status "+trim(x.BookingStatus)+" ("+rt+"); "+rt+" is sent")
		}
		route = statusRoute{typeOf: func(s string) (string, error) { return b.res.Code(mapBlockResv, s) }}
		if b.res.Catalogue != nil {
			route.flow = b.res.Catalogue.BlockStatusFlow()
		}
		if status != startStatus && rt != "" {
			var err error
			if next, err = route.change(startStatus, status, rt); err != nil {
				b.ps.add(SeverityError, "mfBookingStatus", trim(x.BookingStatus), err.Error())
			}
		}
	}
	if m := b.code(mapMarket, "mfMarketCode", x.MarketCode, SeverityError); m != "" {
		d.MarketCode = &BlockMarket{MarketCode: m}
	}
	if s := b.code(mapSource, "mfSourceCode", x.SourceCode, SeverityError); s != "" {
		d.SourceOfSale = &BlockSourceOfSale{SourceCode: BlockSourceCode{SourceCode: s}}
	}

	item := BlockItem{
		BlockDetails:       d,
		BlockOwners:        b.blockOwners(x, opt.HotelID),
		BlockProfiles:      b.blockProfiles(x.Profiles, opt),
		HotelID:            opt.HotelID,
		ReservationDetails: BlockResDetails{InventoryControl: inventory, RatePlanCode: b.blockRates(x)},
	}
	// A zero-day block has no night to allot: V5 writes no grid for it (PSMCQ: none of 96),
	// and none is sent even if rows are there.
	var grid []BlockGridRoomType
	if !zeroDay {
		grid = b.blockGrid(x.Grid, opt.BusinessDate)
	} else if len(x.Grid) > 0 {
		b.ps.add(SeverityWarning, "InventoryBlocks", "", "zero-day block: room grid left out")
	}
	if c := trim(x.CutoffDays); c != "" {
		if n, err := strconv.Atoi(c); err == nil && n >= 0 {
			item.ReservationDetails.CutOffDays = &n
		} else {
			b.ps.add(SeverityWarning, "mfCutoffDays", c, "not a number of days, left out")
		}
	}
	if trim(x.BookingType) != "" {
		// No mapping file or cloud list for the business block type yet.
		b.ps.add(SeverityWarning, "@mfBookingType", trim(x.BookingType), "block type not migrated (no mapping)")
	}
	return &BlockBody{Blocks: BlockList{BlockInfo: []BlockInfo{{Block: item}}}, Next: next, Grid: grid, route: route}, b.ps
}

// blockNameMax: OPERA Cloud keeps 40 characters of a block name although blk.json allows 2000;
// UAT stored "East Design - Yeoh Eoh Si Association 19" for a 41-character name and answered
// success (block 159564, 2026-11-03). The name is cut as OPERA would, with a warning.
const blockNameMax = 40

func (b *builder) blockName(v string) string {
	v = trim(v)
	if r := []rune(v); len(r) > blockNameMax {
		b.ps.add(SeverityWarning, "inventoryBlockName", v, fmt.Sprintf("over %d characters: cut to %q (OPERA Cloud keeps %d)", blockNameMax, string(r[:blockNameMax]), blockNameMax))
		return strings.TrimSpace(string(r[:blockNameMax]))
	}
	return v
}

// blockRates: the primary allotment rate code first, then the others; ratePlanCodes when the
// export has no AllotmentRateCodes. A block without a rate code, with nights or not, leaves it
// out with a warning, never sent empty (decisions.md 2026-11-18 for zero-day blocks, 2026-11-23
// for blocks with nights: PDXSIN has 265 such blocks; the grid needs no rate plan).
func (b *builder) blockRates(x *oxi.Block) []BlockRatePlan {
	type rc struct {
		v5      string
		primary bool
	}
	var in []rc
	for _, r := range x.RateCodes {
		if c := trim(r.RateCode); c != "" {
			in = append(in, rc{c, trim(r.Primary) == "1"})
		}
	}
	if len(in) == 0 {
		for _, c := range strings.Split(x.RatePlanCodes, ",") {
			if c = trim(c); c != "" {
				in = append(in, rc{c, len(in) == 0})
			}
		}
	}
	if len(in) == 0 {
		b.ps.add(SeverityWarning, "AllotmentRateCodes", "", "block has no rate code: left out")
		return nil
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].primary && !in[j].primary })
	var out []BlockRatePlan
	for _, r := range in {
		if c := b.code(mapRatePlan, "AllotmentRateCodes/AllotmentRateCode/@rateCode", r.v5, SeverityError); c != "" {
			out = append(out, BlockRatePlan{Primary: r.primary, RatePlanCode: c})
		}
	}
	return out
}

func (b *builder) blockOwners(x *oxi.Block, hotelID string) *BlockOwners {
	v5 := trim(x.Owner)
	if v5 == "" {
		return nil
	}
	c := b.code(mapBlockOwner, "owner", v5, SeverityError)
	if c == "" {
		return nil
	}
	return &BlockOwners{Owner: []BlockOwner{{Hotel: CodeRef{Code: hotelID}, OwnerCode: c, Ownership: "Block", Primary: true}}}
}

func (b *builder) blockProfiles(in []oxi.Profile, opt BlockOptions) *BlockProfiles {
	var out []BlockProfile
	primary := map[string]bool{} // block profile type -> a primary one is set
	for i, p := range in {
		f := fmt.Sprintf("AssociatedProfiles/Profile[%d]", i+1)
		v5 := trim(p.ResortProfileID)
		typ := strings.ToUpper(trim(p.ProfileType))
		bt, ok := blockProfileTypes[typ]
		switch {
		case v5 == "":
			b.ps.add(SeverityError, f+"/mfResortProfileID", "", "block profile has no V5 profile ID")
			continue
		case !ok:
			// A guest cannot be attached to a block in OPERA Cloud (blockProfileTypeType).
			b.ps.add(SeverityWarning, f+"/@profileType", typ, "profile type cannot be attached to a block, left out")
			continue
		}
		id := "{{profile:" + v5 + "}}"
		if opt.ProfileID != nil {
			id = opt.ProfileID(v5)
		}
		out = append(out, BlockProfile{BlockProfileType: bt, Primary: !primary[bt], ProfileIDList: []IDRef{{ID: id, Type: "Profile"}}})
		primary[bt] = true
	}
	if len(out) == 0 {
		return nil
	}
	return &BlockProfiles{BlockProfile: out}
}

// blockGrid: one entry per room type (sorted) with one night each (sorted): the allotted rooms,
// the V5 cut-off date and the 1-4 person rates. V5 pickup (mfNumberSold, mfPickedUpOcc*) is not
// sent. Nights and cut-off dates before the business date are history and left out.
func (b *builder) blockGrid(rows []oxi.BlockGridRow, businessDate string) []BlockGridRoomType {
	byType := map[string][]BlockGridNight{}
	seen := map[string]bool{}
	var pastNights, pastCutoffs int
	for i, r := range rows {
		f := fmt.Sprintf("InventoryBlocks/InventoryBlock[%d]", i+1)
		date := b.date(f+"/mfInventoryDate", firstN(trim(r.Date), 10))
		rt := b.code(mapRoomType, f+"/inventoryCode", r.RoomType, SeverityError)
		if date == "" || rt == "" {
			if trim(r.Date) == "" {
				b.ps.add(SeverityError, f+"/mfInventoryDate", "", "grid row has no date")
			}
			continue
		}
		if key := date + "|" + rt; seen[key] {
			b.ps.add(SeverityError, f, trim(r.RoomType), "room type twice on "+date)
			continue
		} else {
			seen[key] = true
		}
		if businessDate != "" && date < businessDate {
			pastNights++
			continue
		}
		n := BlockGridNight{Start: date, End: date, Inventory: BlockGridInventory{OnePerson: b.count(f+"/numberToBlock", r.Rooms)}}
		if c := trim(r.CutoffDate); c != "" {
			if cd := b.date(f+"/mfCutoffDate", firstN(c, 10)); cd != "" {
				if businessDate != "" && cd < businessDate {
					pastCutoffs++
				} else {
					n.Inventory.CutoffDate = cd
				}
			}
		}
		var rate BlockGridRate
		for _, p := range []struct {
			field, v string
			dst      **Money
		}{{"mfRate1", r.Rate1, &rate.OnePerson}, {"mfRate2", r.Rate2, &rate.TwoPerson}, {"mfRate3", r.Rate3, &rate.ThreePerson}, {"mfRate4", r.Rate4, &rate.FourPerson}} {
			if trim(p.v) == "" {
				continue
			}
			// 0 is V5's empty grid rate (PDXSIN: 976 of them): no rate, left out.
			if m, ok := b.money(f+"/"+p.field, p.v); ok && m != 0 {
				*p.dst = &m
			}
		}
		n.Rate = rate
		byType[rt] = append(byType[rt], n)
	}
	if pastNights > 0 {
		b.ps.add(SeverityWarning, "InventoryBlocks", "", fmt.Sprintf("%d grid row(s) before the business date %s left out", pastNights, businessDate))
	}
	if pastCutoffs > 0 {
		b.ps.add(SeverityWarning, "InventoryBlocks/InventoryBlock/mfCutoffDate", "", fmt.Sprintf("%d cut-off date(s) before the business date %s left out", pastCutoffs, businessDate))
	}
	if len(byType) == 0 {
		// No grid rows at all: a V5 header-only block (PDXSIN: 38 blocks with nights), posted
		// without a grid (decisions.md 2026-11-23). Rows that failed are reported above.
		if len(rows) == 0 {
			b.ps.add(SeverityWarning, "InventoryBlocks", "", "block has no room grid: header only")
		}
		return nil
	}
	types := make([]string, 0, len(byType))
	for rt := range byType {
		types = append(types, rt)
	}
	sort.Strings(types)
	out := make([]BlockGridRoomType, 0, len(types))
	for _, rt := range types {
		nights := byType[rt]
		sort.Slice(nights, func(i, j int) bool { return nights[i].Start < nights[j].Start })
		// The rates of a night move to the RATES group; the INITIAL night keeps rate {}.
		var rates []BlockGridNight
		for i, n := range nights {
			if n.Rate != (BlockGridRate{}) {
				rates = append(rates, BlockGridNight{Start: n.Start, End: n.End, Rate: n.Rate, Inventory: BlockGridInventory{ratesOnly: true}})
				nights[i].Rate = BlockGridRate{}
			}
		}
		var groups []BlockGridDates
		if len(rates) > 0 {
			groups = append(groups, BlockGridDates{Allocation: gridRatesAllocation, RoomAllocationInfo: rates})
		}
		groups = append(groups, BlockGridDates{Allocation: gridAllocation, RoomAllocationInfo: nights})
		out = append(out, BlockGridRoomType{AllocationGridDates: groups, RoomType: rt})
	}
	return out
}
