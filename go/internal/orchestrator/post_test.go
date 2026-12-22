package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// fakeCloud keeps created profiles and AR accounts in memory. Its search is loose on purpose
// (every profile of the type, like OHIP's prefix match on the name), so only the client-side
// comparison decides a match.
type fakeCloud struct {
	mu       sync.Mutex
	profiles map[string]json.RawMessage // cloud ID -> profileDetails
	accounts []ohip.ARAccount
	arBodies []string
	next     int
	creates  int
	arPosts  int
	searches int
	// stayCounts: cloud profile ID -> its stay history count (phase 22a); stayReads counts
	// the reads.
	stayCounts       map[string]int
	profileStayReads int
	// keywordSearches counts the searches by keyword (the V5 ID stamp, phase 22b).
	keywordSearches int
	// createErr, when set, decides the answer of the n-th create (1-based); lost=true means
	// the profile was stored although an error is returned (answer lost on the way back).
	createErr func(n int) (err error, lost bool)
	arErr     func(n int) (err error, lost bool)
	// profileSent: operation and body of every profile create, as sent (phase 32k).
	profileSent [][2]string

	reservations map[string]string // cloud ID -> PMSID
	resBodies    []string          // every reservation create body, as sent
	resCreates   int
	resSearches  int
	resErr       func(n int) (err error, lost bool)

	routing    map[string][]ohip.RoutedFolio // cloud reservation ID -> its folio routings
	routePosts int
	routeReads int // ReservationRouting calls (phase 47: a re-send compares no routing)
	routeErr   func(n int) (err error, lost bool)
	routeDrop  bool // answer success but store nothing, as UAT did
	// roomRoutingBodies are the room-routing bodies posted (phase 17l).
	roomRoutingBodies []string

	keywords map[string][]ohip.KeywordKey // cloud profile ID -> its keywords
	kwReads  int                          // ProfileKeywords calls
	// prefs: cloud profile ID -> its preferences (phase 17r); prefPosts counts postPreference.
	prefs     map[string][]ohip.ProfilePreference
	prefPosts int
	prefBody  string
	prefDrop  bool // answer success but store nothing
	prefFlip  bool // store each preference with the other global flag
	kwPuts    int
	kwErr     func(n int) (err error, lost bool)
	kwDrop    bool // answer 200 but store nothing, as UAT did with a "keyword" field

	negotiated  map[string][]ohip.NegotiatedKey        // cloud profile ID -> its negotiated rates
	commissions map[string][]ohip.CommissionAccountKey // cloud profile ID -> its commission accounts
	commPuts    int                                    // commission account POSTs and PUTs
	commSet     []bool                                 // per call: true = the PUT
	commDels    []ohip.CommissionAccountKey            // deleteProfileCommissionAccount calls
	commErr     func(n int) (error, bool)              // error for the nth setProfileCommissionAccount; true: applied anyway
	commDrop    bool                                   // accept setProfileCommissionAccount but store nothing
	// Phase 59d deletes: what each delete call removed, and the refusal of deleteAccount.
	kwDels    []string                          // "type=value" per keyword-removal putProfile
	prefDels  []string                          // "type/value global|hotel" per deletePreference / deleteGlobalPreference
	negDels   []string                          // "plan start" per deleteNegotiatedRates
	arDels    []string                          // account IDs per deleteAccount
	arDelErr  error                             // deleteAccount answer (nil: deleted)
	relations map[string][]ohip.RelationshipKey // cloud profile ID -> its relationships (both sides, as OPERA)
	relPosts  int
	relErr    func(n int) (error, bool) // error for the nth postProfileRelationship; true: applied anyway (lost answer)
	// cashiering: cloud profile ID -> its cashiering details (phase 31a); the PUT replaces them.
	cashiering map[string][]ohip.CashieringDetail
	cashPuts   int
	cashBodies []string
	cashErr    func(n int) (error, bool) // error for the nth PUT; true: applied anyway (lost answer)
	cashDrop   bool                      // accept the PUT but store nothing
	relDrop    bool                      // accept postProfileRelationship but store nothing
	negPosts   int
	negErr     func(n int) (err error, lost bool)
	negDrop    bool

	fixed      map[string][]ohip.FixedChargeKey // cloud reservation ID -> its fixed charges
	fixedPosts int
	fixedErr   func(n int) (err error, lost bool)
	fixedDrop  bool // answer success but store nothing

	items     map[string]map[string]int // item code -> date -> available; nil = plenty of every item
	itemReads int

	shares      map[string][]string // cloud main reservation ID -> joined cloud IDs
	shareBodies []string            // "<main ID> <body>" per combine call
	sharePosts  int
	shareReads  int
	shareErr    func(n int) (err error, lost bool)
	shareDrop   bool

	blocks       map[string]string // cloud block ID -> block code
	blockStatus  map[string]string // cloud block ID -> status
	blockBodies  []string
	blockCreates int
	blockFinds   int
	blockErr     func(n int) (err error, lost bool)
	statusBodies []string
	statusErr    func(n int) (err error, lost bool)

	grids      map[string]map[string]map[string]int // cloud block ID -> room type -> night -> rooms
	gridBodies []string
	gridErr    func(n int) (err error, lost bool)
	gridDrop   bool                                            // answer success but store nothing, as UAT did with "Initial"
	rates      map[string]map[string]map[string]ohip.BlockRate // cloud block ID -> room type -> night -> rates
	rateDrop   bool                                            // store the rooms, drop the rates (UAT: rates inside INITIAL)
	free       map[string]int                                  // room type -> free rooms each night; nil = 99 of each test type

	stays         map[string]ohip.ReservationStay // cloud reservation ID -> status and room
	assignBodies  []string                        // "<reservation ID> <body>" per room assignment
	assignErr     error                           // answer to every room assignment (nil = success)
	checkInBodies []string                        // "<reservation ID> <body>" per check-in
	checkInErr    func(n int) (err error, lost bool)
	onCheckIn     func(id string)         // called before the lock, so a test sees calls that overlap
	checkInDrop   bool                    // answer success but stay Reserved
	cancelBodies  []string                // "<reservation ID> <body>" per cancel
	stayRecords   map[string]ohip.StayHit // stay record ID -> what it holds (Status: the guest)
	stayBodies    []string                // every postStayRecord body
	stayFinds     int
	stayErr       func(n int) (err error, lost bool)
	stayNoID      bool // answer 201 without a usable record ID, as UAT did
	cancelErr     func(n int) (err error, lost bool)
	// reinstateBodies: "<reservation ID> <body>" per putReinstateReservation (phase 59f);
	// reinstateErr answers them (nil = success, the reservation becomes Reserved).
	reinstateBodies []string
	reinstateErr    func(n int) (err error, lost bool)
	stayReads       int

	roomStays  map[string]json.RawMessage // cloud reservation ID -> room stay as created or updated
	linkBodies []string                   // "<reservation ID> <body>" per putReservation
	linkErr    func(n int) (err error, lost bool)
	linkDrop   bool // answer success but keep the old room stay
	// resDocs: the cloud reservation as getReservation returns it (phase 19c), without the
	// room stay and status (roomStays, stays); whole updates change it like OPERA.
	shareBreaks int
	breakErr    func(n int) (err error, lost bool)
	resDocs     map[string]map[string]any
	resReads    int
	subIDs      int

	ratePlans   map[string]bool // rate plan code -> schedules defined
	rateBodies  []string        // every postRatePlan body
	rateGets    int
	rateErr     func(n int) (err error, lost bool)
	packages    map[string]bool // package codes in the cloud
	pkgBodies   []string        // every postPackage body
	pkgGets     int
	pkgErr      func(n int) (err error, lost bool)
	schedBodies []string // "<code> <body>" per postRatePlanSchedules
	schedErr    func(n int) (err error, lost bool)

	restr restrictionFake // restrictions (restriction_post_test.go)

	rateUpd rateUpdateFake    // rate plans as OPERA keeps them (phase 19d, rate_update_test.go)
	blkUpd  blockUpdateFake   // block headers and dates (phase 19e, block_update_test.go)
	pkgUpd  packageUpdateFake // packages as OPERA keeps them (phase 19e, block_update_test.go)

	// Profile updates (phase 19b, profile_update_test.go).
	profilePuts      int
	profilePutBodies []string
	profilePutOnce   []bool // per putProfile update: sent under ohip.NoRepeat (phase 32l)
	profilePutErr    func(n int) (err error, lost bool)
	profilePutDrop   bool // answer 200 but store nothing
	profileReads     int
}

func (f *fakeCloud) GetReservationRoomStay(_ context.Context, id string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.roomStays[id]
	if !ok {
		return nil, &ohip.HTTPError{Op: "getReservation", Status: 404, Detail: "reservation not found"}
	}
	return s, nil
}

func (f *fakeCloud) UpdateReservation(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linkBodies = append(f.linkBodies, id+" "+string(body))
	var err error
	lost := false
	if f.linkErr != nil {
		err, lost = f.linkErr(len(f.linkBodies))
	}
	if err != nil && !lost {
		return err
	}
	var b struct {
		Reservations []struct {
			RoomStay json.RawMessage `json:"roomStay"`
		} `json:"reservations"`
	}
	if e := json.Unmarshal(body, &b); e != nil || len(b.Reservations) != 1 {
		return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "bad body"}
	}
	if !f.linkDrop {
		if len(b.Reservations[0].RoomStay) > 0 {
			f.roomStays[id] = b.Reservations[0].RoomStay
		}
		f.applyResUpdate(id, body)
	}
	return err
}

func (f *fakeCloud) GetReservationStay(_ context.Context, id string) (ohip.ReservationStay, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stayReads++
	s, ok := f.stays[id]
	if !ok {
		return s, &ohip.HTTPError{Op: "getReservation", Status: 404, Detail: "reservation not found"}
	}
	return s, nil
}

func (f *fakeCloud) AssignRoom(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.assignBodies = append(f.assignBodies, id+" "+string(body))
	if f.assignErr != nil {
		return f.assignErr
	}
	var req transform.RoomAssignmentRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	s := f.stays[id]
	s.Room = req.Criteria.RoomID
	f.stays[id] = s
	// The nights of the room stay get the room too (getReservation roomRates).
	var stay map[string]any
	if json.Unmarshal(f.roomStays[id], &stay) == nil && stay != nil {
		rates, _ := stay["roomRates"].([]any)
		for _, r := range rates {
			if rr, ok := r.(map[string]any); ok {
				rr["roomId"] = req.Criteria.RoomID
			}
		}
		f.roomStays[id], _ = json.Marshal(stay)
	}
	return nil
}

// FindStayRecords lists the stay records of the guest that start on arrival.
func (f *fakeCloud) FindStayRecords(_ context.Context, profileID, arrival string) ([]ohip.StayHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stayFinds++
	var out []ohip.StayHit
	for _, h := range f.stayRecords {
		if h.Arrival == arrival && h.Status == profileID {
			out = append(out, h)
		}
	}
	return out, nil
}

func (f *fakeCloud) CreateStayRecord(_ context.Context, body []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stayBodies = append(f.stayBodies, string(body))
	var err error
	lost := false
	if f.stayErr != nil {
		err, lost = f.stayErr(len(f.stayBodies))
	}
	if err != nil && !lost {
		return "", err
	}
	var b transform.StayBody
	if e := json.Unmarshal(body, &b); e != nil {
		return "", e
	}
	r := b.StayRecord.StayRecordsList[0]
	if f.stayRecords == nil {
		f.stayRecords = map[string]ohip.StayHit{}
	}
	id := fmt.Sprintf("S%d", len(f.stayBodies))
	f.stayRecords[id] = ohip.StayHit{ID: id, Confirmation: r.ConfirmationNumber, Arrival: r.ArrivalDate, Departure: r.DepartureDate, Status: r.GuestNameID}
	if f.stayNoID {
		return "", err
	}
	return id, err
}

func (f *fakeCloud) GetStayRecord(_ context.Context, id string) (ohip.StayHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h, ok := f.stayRecords[id]
	if !ok {
		return h, &ohip.HTTPError{Op: "getStayRecordDetail", Status: 404}
	}
	return h, nil
}

// CancelReservation: the reservation becomes Cancelled; the answer's number is CXL<n>.
func (f *fakeCloud) CancelReservation(_ context.Context, id string, body []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelBodies = append(f.cancelBodies, id+" "+string(body))
	var err error
	lost := false
	if f.cancelErr != nil {
		err, lost = f.cancelErr(len(f.cancelBodies))
	}
	if err != nil && !lost {
		return "", err
	}
	s, ok := f.stays[id]
	if !ok {
		return "", &ohip.HTTPError{Op: "postCancelReservation", Status: 404, Detail: "reservation not found"}
	}
	s.Status = "Cancelled"
	f.stays[id] = s
	return fmt.Sprintf("CXL%d", len(f.cancelBodies)), err
}

// ReinstateReservation: a Cancelled reservation becomes Reserved, as on UAT (phase 59f); one
// that is not Cancelled is refused.
func (f *fakeCloud) ReinstateReservation(_ context.Context, id string, body []byte) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reinstateBodies = append(f.reinstateBodies, id+" "+string(body))
	var err error
	lost := false
	if f.reinstateErr != nil {
		err, lost = f.reinstateErr(len(f.reinstateBodies))
	}
	if err != nil && !lost {
		return nil, err
	}
	s, ok := f.stays[id]
	if !ok {
		return nil, &ohip.HTTPError{Op: "putReinstateReservation", Status: 404, Detail: "reservation not found"}
	}
	if s.Status != "Cancelled" {
		return nil, &ohip.HTTPError{Op: "putReinstateReservation", Status: 400, Detail: "reservation is not cancelled"}
	}
	s.Status = "Reserved"
	f.stays[id] = s
	return nil, err
}

// CheckIn: like OPERA, the room in the body must be the reservation's.
func (f *fakeCloud) CheckIn(_ context.Context, id string, body []byte) error {
	if f.onCheckIn != nil {
		f.onCheckIn(id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkInBodies = append(f.checkInBodies, id+" "+string(body))
	var err error
	lost := false
	if f.checkInErr != nil {
		err, lost = f.checkInErr(len(f.checkInBodies))
	}
	if err != nil && !lost {
		return err
	}
	var req transform.CheckInRequest
	if e := json.Unmarshal(body, &req); e != nil {
		return e
	}
	s := f.stays[id]
	if s.Room == "" || s.Room != req.Reservation.RoomID {
		return &ohip.HTTPError{Op: "postCheckIn", Status: 400, Detail: "room " + req.Reservation.RoomID + " is not the reservation's room"}
	}
	if !f.checkInDrop {
		s.Status = "InHouse"
		f.stays[id] = s
	}
	return err
}

// GetAvailability: the same free rooms every night, minus what the fake's blocks hold.
func (f *fakeCloud) GetAvailability(_ context.Context, from, to time.Time) (ohip.Availability, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	free := f.free
	if free == nil {
		free = map[string]int{}
		for _, rt := range []string{"DXAK", "DXAT", "SUAK", "SUAT", "DXTB", "S1KB", "S1TB"} {
			free[rt] = 99
		}
	}
	out := ohip.Availability{House: map[string]int{}, RoomTypes: map[string]map[string]int{}}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		n := d.Format(time.DateOnly)
		for rt, rooms := range free {
			for _, g := range f.grids {
				rooms -= g[rt][n]
			}
			if out.RoomTypes[rt] == nil {
				out.RoomTypes[rt] = map[string]int{}
			}
			out.RoomTypes[rt][n] = rooms
			out.House[n] += rooms
		}
	}
	return out, nil
}

// SetBlockAllocation: like OPERA, the whole grid is refused when one night does not fit.
func (f *fakeCloud) SetBlockAllocation(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gridBodies = append(f.gridBodies, string(body))
	var err error
	lost := false
	if f.gridErr != nil {
		err, lost = f.gridErr(len(f.gridBodies))
	}
	if err != nil && !lost {
		return err
	}
	var req transform.BlockGridRequest
	if e := json.Unmarshal(body, &req); e != nil {
		return e
	}
	if req.Criteria.BlockID.ID != id || f.blocks[id] == "" {
		return &ohip.HTTPError{Op: "putBlockAllocation", Status: 404, Detail: "block not found"}
	}
	if f.gridDrop {
		return err
	}
	b := transform.BlockBody{Grid: req.Criteria.AllocationRoomTypes}
	if f.blkUpd.refuseInitial && f.blockStatus[id] != "INQ" && strings.Contains(string(body), `"INITIAL"`) {
		return &ohip.HTTPError{Op: "putBlockAllocation", Status: 400, Detail: "Grid type INITIAL is not allowed for block status O and allocation class REGULAR_BOOKING. Select a valid grid type for that status and class.; BLK00062"}
	}
	// Like OPERA, a grid call sets the nights it names and keeps the others (phase 59j sends
	// the nights a block gains or loses only). ACTUAL nights are recorded apart: OPERA's reads
	// look the same, only pickup tells them apart (decisions.md 2026-12-10).
	if f.grids == nil {
		f.grids = map[string]map[string]map[string]int{}
	}
	if f.grids[id] == nil {
		f.grids[id] = map[string]map[string]int{}
	}
	for rt, ns := range b.GridRooms() {
		if f.grids[id][rt] == nil {
			f.grids[id][rt] = map[string]int{}
		}
		for n, rooms := range ns {
			f.grids[id][rt][n] = rooms
		}
	}
	for _, rt := range req.Criteria.AllocationRoomTypes {
		for _, g := range rt.AllocationGridDates {
			if g.Allocation != "ACTUAL" {
				continue
			}
			for _, n := range g.RoomAllocationInfo {
				f.blkUpd.actual = append(f.blkUpd.actual, n.Start+" "+rt.RoomType)
				if f.blkUpd.refuseInitial {
					f.openActual(id, rt.RoomType, n.Start, n.Inventory.OnePerson)
				}
			}
		}
	}
	if f.rates == nil {
		f.rates = map[string]map[string]map[string]ohip.BlockRate{}
	}
	if !f.rateDrop {
		if f.rates[id] == nil {
			f.rates[id] = map[string]map[string]ohip.BlockRate{}
		}
		for rt, ns := range b.GridRates() {
			if f.rates[id][rt] == nil {
				f.rates[id][rt] = map[string]ohip.BlockRate{}
			}
			for n, r := range ns {
				var v ohip.BlockRate
				for i, x := range r {
					if x != nil {
						v[i] = *x
					}
				}
				f.rates[id][rt][n] = v
			}
		}
	}
	return err
}

func (f *fakeCloud) BlockRates(_ context.Context, id string, arrival time.Time, nights int) (map[string]map[string]ohip.BlockRate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]map[string]ohip.BlockRate{}
	for rt, g := range f.rates[id] {
		for n, r := range g {
			if t, _ := time.Parse(time.DateOnly, n); !t.Before(arrival) && t.Before(arrival.AddDate(0, 0, nights)) {
				if out[rt] == nil {
					out[rt] = map[string]ohip.BlockRate{}
				}
				out[rt][n] = r
			}
		}
	}
	return out, nil
}

// BlockGrid: Initial is the fake's grid, Pickup the reservations picked up (blkUpd.pickup).
// openActual stores rooms sent as ACTUAL alone (phase 61c); f.mu is held.
func (f *fakeCloud) openActual(id, roomType, night string, rooms int) {
	if f.grids[id][roomType] == nil {
		f.grids[id][roomType] = map[string]int{}
	}
	if f.grids[id][roomType][night] == 0 {
		if f.blkUpd.initialZero == nil {
			f.blkUpd.initialZero = map[string]bool{}
		}
		f.blkUpd.initialZero[night+" "+roomType] = true
	}
	f.grids[id][roomType][night] = rooms
}

func (f *fakeCloud) BlockGrid(_ context.Context, id string, arrival time.Time, nights int, criteria ...string) (map[string]map[string]map[string]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blkUpd.gridReads++
	out := map[string]map[string]map[string]int{}
	for _, k := range criteria {
		src := f.grids[id]
		if k == "Pickup" {
			src = f.blkUpd.pickup[id]
		}
		out[k] = map[string]map[string]int{}
		for rt, g := range src {
			for n, rooms := range g {
				if t, _ := time.Parse(time.DateOnly, n); !t.Before(arrival) && t.Before(arrival.AddDate(0, 0, nights)) {
					if k == "Initial" && f.blkUpd.initialZero[n+" "+rt] {
						rooms = 0
					}
					if out[k][rt] == nil {
						out[k][rt] = map[string]int{}
					}
					out[k][rt][n] = rooms
				}
			}
		}
	}
	return out, nil
}

func (f *fakeCloud) BlockInventory(_ context.Context, id string, arrival time.Time, nights int) (map[string]map[string]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]map[string]int{}
	for rt, g := range f.grids[id] {
		for n, rooms := range g {
			if t, _ := time.Parse(time.DateOnly, n); !t.Before(arrival) && t.Before(arrival.AddDate(0, 0, nights)) {
				if out[rt] == nil {
					out[rt] = map[string]int{}
				}
				out[rt][n] = rooms
			}
		}
	}
	return out, nil
}

func (f *fakeCloud) FindBlocks(_ context.Context, code string) ([]ohip.BlockHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blockFinds++
	var out []ohip.BlockHit
	for id, c := range f.blocks {
		if c == code {
			out = append(out, ohip.BlockHit{ID: id, Status: f.blockStatus[id]})
		}
	}
	return out, nil
}

// ChangeBlockStatus: like OPERA, only from the block's current status.
func (f *fakeCloud) ChangeBlockStatus(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statusBodies = append(f.statusBodies, string(body))
	var err error
	lost := false
	if f.statusErr != nil {
		err, lost = f.statusErr(len(f.statusBodies))
	}
	if err != nil && !lost {
		return err
	}
	var b transform.BlockStatusRequest
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if c := b.ChangeBlockStatus; c.CurrentBlockStatus != f.blockStatus[id] || c.BlockID.ID != id {
		return &ohip.HTTPError{Op: "putBlockStatus", Status: 400, Detail: "current status is " + f.blockStatus[id]}
	}
	f.blockStatus[id] = b.ChangeBlockStatus.NewBlockStatus
	return err
}

func (f *fakeCloud) CreateBlock(_ context.Context, body []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blockCreates++
	f.blockBodies = append(f.blockBodies, string(body))
	var err error
	lost := false
	if f.blockErr != nil {
		err, lost = f.blockErr(f.blockCreates)
	}
	if err != nil && !lost {
		return "", err
	}
	var b transform.BlockBody
	if e := json.Unmarshal(body, &b); e != nil {
		return "", e
	}
	if f.blocks == nil {
		f.blocks, f.blockStatus = map[string]string{}, map[string]string{}
	}
	f.next++
	id := fmt.Sprint(f.next)
	d := b.Blocks.BlockInfo[0].Block.BlockDetails
	if d.BlockStatus.BookingStatus.Status.Code != transform.DefaultStartStatus {
		// Like UAT: BLK01122 "Please enter correct block status code" for any other status.
		return "", &ohip.HTTPError{Op: "postBlock", Status: 400, Detail: "Please enter correct block status code"}
	}
	f.blocks[id] = d.BlockCode
	f.blockStatus[id] = d.BlockStatus.BookingStatus.Status.Code
	f.blkUpd.setBlock(id, b.Blocks.BlockInfo[0].Block)
	return id, err
}

func (f *fakeCloud) ReservationShares(_ context.Context, id string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shareReads++
	// Like OPERA, every leg sees all the others: the joins of a main leg; the main and the other
	// joins of a join leg (PDXSIN-PRD 2026-11-30: a sharer of a share of 3 listed both others).
	out := append([]string(nil), f.shares[id]...)
	for main, joins := range f.shares {
		if main != id && slices.Contains(joins, id) {
			out = append(out, main)
			for _, j := range joins {
				if j != id {
					out = append(out, j)
				}
			}
		}
	}
	return out, nil
}

// BreakShare separates the reservation from every share (deleteShareReservation).
func (f *fakeCloud) BreakShare(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shareBreaks++
	if f.breakErr != nil {
		if err, lost := f.breakErr(f.shareBreaks); err != nil && !lost {
			return err
		} else if err != nil {
			f.breakShare(id) // done, answer lost
			return err
		}
	}
	f.breakShare(id)
	return nil
}

func (f *fakeCloud) breakShare(id string) {
	delete(f.shares, id)
	for main, joins := range f.shares {
		joins = slices.DeleteFunc(joins, func(j string) bool { return j == id })
		if len(joins) == 0 {
			delete(f.shares, main)
		} else {
			f.shares[main] = joins
		}
	}
}

func (f *fakeCloud) CombineShares(_ context.Context, mainID string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sharePosts++
	f.shareBodies = append(f.shareBodies, mainID+" "+string(body))
	var err error
	lost := false
	if f.shareErr != nil {
		err, lost = f.shareErr(f.sharePosts)
	}
	if err != nil && !lost {
		return err
	}
	var b transform.CombineShareRequest
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if f.shareDrop {
		return nil
	}
	if f.shares == nil {
		f.shares = map[string][]string{}
	}
	f.shares[mainID] = append(f.shares[mainID], b.Criteria.ExistingReservationID.ID)
	return err
}

var roomIDField = regexp.MustCompile(`"roomId":"([^"]+)"`)

func newFakeCloud() *fakeCloud {
	return &fakeCloud{profiles: map[string]json.RawMessage{}, reservations: map[string]string{}, routing: map[string][]ohip.RoutedFolio{}, next: 900}
}

func (f *fakeCloud) SearchProfileIDs(_ context.Context, q ohip.ProfileQuery) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches++
	if q.Keyword != "" {
		f.keywordSearches++
	}
	var ids []string
	for id, raw := range f.profiles {
		var d struct{ ProfileType string }
		json.Unmarshal(raw, &d)
		if d.ProfileType != q.ProfileType {
			continue
		}
		// Like OPERA, the keyword filter matches a keyword value of any type.
		if q.Keyword != "" && !slices.ContainsFunc(f.keywords[id], func(k ohip.KeywordKey) bool { return k.Keyword == q.Keyword }) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

func (f *fakeCloud) GetProfileDetails(_ context.Context, id string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.profiles[id], nil
}

func (f *fakeCloud) ProfileStayCount(_ context.Context, id string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.profileStayReads++
	return f.stayCounts[id], nil
}

func (f *fakeCloud) CreateProfile(_ context.Context, op string, body []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates++
	f.profileSent = append(f.profileSent, [2]string{op, string(body)})
	var err error
	lost := false
	if f.createErr != nil {
		err, lost = f.createErr(f.creates)
	}
	if err != nil && !lost {
		return "", err
	}
	var b struct {
		ProfileDetails json.RawMessage `json:"profileDetails"`
		CompanyDetails json.RawMessage `json:"companyDetails"`
	}
	json.Unmarshal(body, &b)
	d := b.ProfileDetails
	if op == "postCompanyProfile" {
		d = b.CompanyDetails
	}
	// Like OPERA, give every stored address an ID.
	var m map[string]any
	json.Unmarshal(d, &m)
	if a, ok := m["addresses"].(map[string]any); ok {
		for i, ai := range a["addressInfo"].([]any) {
			ai.(map[string]any)["id"] = fmt.Sprint("ADDR", i+1)
		}
	}
	assignSubRecordIDs(m)
	d, _ = json.Marshal(m)
	f.next++
	id := fmt.Sprint(f.next)
	f.profiles[id] = d
	return id, err
}

func (f *fakeCloud) FindARAccounts(_ context.Context, no string) ([]ohip.ARAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []ohip.ARAccount
	for _, a := range f.accounts {
		if a.AccountNo == no {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeCloud) CreateARAccount(_ context.Context, body []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.arPosts++
	f.arBodies = append(f.arBodies, string(body))
	var err error
	lost := false
	if f.arErr != nil {
		err, lost = f.arErr(f.arPosts)
	}
	if err != nil && !lost {
		return "", err
	}
	var b struct {
		Criteria struct {
			AccountNo string
			ProfileID struct{ ID string }
		}
	}
	json.Unmarshal(body, &b)
	f.next++
	id := fmt.Sprint(f.next)
	f.accounts = append(f.accounts, ohip.ARAccount{ID: id, AccountNo: b.Criteria.AccountNo, ProfileID: b.Criteria.ProfileID.ID})
	return id, err
}

func (f *fakeCloud) FindReservations(_ context.Context, sys, id string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resSearches++
	var out []string
	for cid, pms := range f.reservations {
		if sys == PMSID && pms == id {
			out = append(out, cid)
		}
	}
	return out, nil
}

func (f *fakeCloud) CreateReservation(_ context.Context, body []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resCreates++
	f.resBodies = append(f.resBodies, string(body))
	var err error
	lost := false
	if f.resErr != nil {
		err, lost = f.resErr(f.resCreates)
	}
	if err != nil && !lost {
		return "", err
	}
	var b transform.ReservationBody
	if e := json.Unmarshal(body, &b); e != nil {
		return "", e
	}
	if needs, _, _ := transform.ItemNeeds(&b); f.items != nil {
		for _, n := range needs { // like OPERA: the reservation's items are taken from the stock
			f.items[n.Code][n.Date] -= n.Quantity
		}
	}
	f.next++
	id := fmt.Sprint(f.next)
	if f.stays == nil {
		f.stays = map[string]ohip.ReservationStay{}
	}
	stay := ohip.ReservationStay{Status: "Reserved", Confirmation: "C" + id}
	if m := roomIDField.FindStringSubmatch(string(body)); m != nil {
		stay.Room = m[1]
	}
	f.stays[id] = stay
	if f.roomStays == nil {
		f.roomStays = map[string]json.RawMessage{}
	}
	var created struct {
		Reservations struct {
			Reservation []struct {
				RoomStay json.RawMessage `json:"roomStay"`
			} `json:"reservation"`
		} `json:"reservations"`
	}
	if json.Unmarshal(body, &created) == nil && len(created.Reservations.Reservation) > 0 {
		f.roomStays[id] = created.Reservations.Reservation[0].RoomStay
	}
	for _, r := range b.Reservations.Reservation {
		for _, e := range r.ExternalReferences {
			if e.IDContext == PMSID {
				f.reservations[id] = e.ID
			}
		}
		if len(r.ReservationGuests) > 0 && len(r.ReservationGuests[0].ProfileInfo.ProfileIDList) > 0 {
			stay.Guest = r.ReservationGuests[0].ProfileInfo.ProfileIDList[0].ID
			f.stays[id] = stay
		}
		f.storeResDoc(id, r)
	}
	return id, err
}

func (f *fakeCloud) ProfileCommissionAccounts(_ context.Context, id string) ([]ohip.CommissionAccountKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ohip.CommissionAccountKey(nil), f.commissions[id]...), nil
}

// AddProfileCommissionAccount and SetProfileCommissionAccount keep one account per hotel, as
// OPERA: the POST adds it, the PUT changes an existing one and is refused without one.
func (f *fakeCloud) AddProfileCommissionAccount(ctx context.Context, id string, body []byte) error {
	return f.commissionAccount(id, body, false)
}

func (f *fakeCloud) SetProfileCommissionAccount(ctx context.Context, id string, body []byte) error {
	return f.commissionAccount(id, body, true)
}

func (f *fakeCloud) commissionAccount(id string, body []byte, set bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commPuts++
	if set && len(f.commissions[id]) == 0 {
		return &ohip.HTTPError{Op: "setProfileCommissionAccount", Status: 400, Detail: "Profile commission account not found."}
	}
	if !set && len(f.commissions[id]) > 0 {
		return &ohip.HTTPError{Op: "postProfileCommissionAccount", Status: 400, Detail: "commission account exists"}
	}
	f.commSet = append(f.commSet, set)
	var err error
	lost := false
	if f.commErr != nil {
		err, lost = f.commErr(f.commPuts)
	}
	if err != nil && !lost {
		return err
	}
	var b transform.CommissionAccountBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if f.commDrop || f.profiles[id] == nil || b.Criteria.ProfileID.ID != id {
		return err
	}
	if f.commissions == nil {
		f.commissions = map[string][]ohip.CommissionAccountKey{}
	}
	c := b.Criteria
	if set {
		// As on UAT: the PUT changes the code and keeps the bank account.
		f.commissions[id][0].Code = c.CommissionCode.Code
		return err
	}
	f.commissions[id] = []ohip.CommissionAccountKey{{HotelID: c.HotelID, BankAccount: c.BankAccountID.ID, Code: c.CommissionCode.Code}}
	return err
}

func (f *fakeCloud) DeleteProfileCommissionAccount(_ context.Context, id string, k ohip.CommissionAccountKey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commDels = append(f.commDels, k)
	n := len(f.commissions[id])
	f.commissions[id] = slices.DeleteFunc(f.commissions[id], func(a ohip.CommissionAccountKey) bool { return a == k })
	if len(f.commissions[id]) == n {
		return &ohip.HTTPError{Op: "deleteProfileCommissionAccount", Status: 404, Detail: "not found"}
	}
	return nil
}

func (f *fakeCloud) ProfileRelationships(_ context.Context, id string) ([]ohip.RelationshipKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ohip.RelationshipKey(nil), f.relations[id]...), nil
}

func (f *fakeCloud) AddProfileRelationship(_ context.Context, src, tgt string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.relPosts++
	var err error
	lost := false
	if f.relErr != nil {
		err, lost = f.relErr(f.relPosts)
	}
	if err != nil && !lost {
		return err
	}
	var b transform.RelationshipBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if f.relDrop || f.profiles[src] == nil || f.profiles[tgt] == nil {
		return err
	}
	if f.relations == nil {
		f.relations = map[string][]ohip.RelationshipKey{}
	}
	r := b.Relationship
	f.relations[src] = append(f.relations[src], ohip.RelationshipKey{ProfileID: tgt, SourceRelation: r.SourceRelation, TargetRelation: r.TargetRelation})
	f.relations[tgt] = append(f.relations[tgt], ohip.RelationshipKey{ProfileID: src, SourceRelation: r.TargetRelation, TargetRelation: r.SourceRelation})
	return err
}

func (f *fakeCloud) ProfileNegotiatedRates(_ context.Context, id string) ([]ohip.NegotiatedKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ohip.NegotiatedKey(nil), f.negotiated[id]...), nil
}

func (f *fakeCloud) CreateNegotiatedRates(_ context.Context, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.negPosts++
	var err error
	lost := false
	if f.negErr != nil {
		err, lost = f.negErr(f.negPosts)
	}
	if err != nil && !lost {
		return err
	}
	var b transform.NegotiatedRatesBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if f.negDrop {
		return err
	}
	if f.negotiated == nil {
		f.negotiated = map[string][]ohip.NegotiatedKey{}
	}
	for _, r := range b.NegotiatedRates {
		for _, p := range r.NegotiatedProfile {
			id := p.ProfileIDList[0].ID
			if f.profiles[id] == nil {
				continue
			}
			for _, i := range p.RateInfoList {
				f.negotiated[id] = append(f.negotiated[id], ohip.NegotiatedKey{RatePlan: r.RatePlanCode, Start: i.NewTimeSpan.StartDate, End: i.NewTimeSpan.EndDate})
			}
		}
	}
	return err
}

func (f *fakeCloud) ProfileKeywords(_ context.Context, id string) ([]ohip.KeywordKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kwReads++
	return append([]ohip.KeywordKey(nil), f.keywords[id]...), nil
}

func (f *fakeCloud) AddProfileKeywords(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kwPuts++
	var err error
	lost := false
	if f.kwErr != nil {
		err, lost = f.kwErr(f.kwPuts)
	}
	if err != nil && !lost {
		return err
	}
	var b transform.KeywordsBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if f.profiles[id] == nil || f.kwDrop || len(b.ProfileIDList) != 1 || b.ProfileIDList[0].ID != id {
		return err
	}
	if f.keywords == nil {
		f.keywords = map[string][]ohip.KeywordKey{}
	}
	for _, k := range b.ProfileDetails.Keywords.Keyword {
		f.keywords[id] = append(f.keywords[id], ohip.KeywordKey{Type: k.Type, Keyword: k.KeywordDetail.NewKeyword})
	}
	return err
}

func (f *fakeCloud) ProfilePreferences(_ context.Context, id string) ([]ohip.ProfilePreference, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ohip.ProfilePreference(nil), f.prefs[id]...), nil
}

// AddProfilePreferences stores the preferences of a postPreference body, as UAT does with
// Oracle's sample shape (profileIdList one object).
func (f *fakeCloud) AddProfilePreferences(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prefPosts++
	f.prefBody = string(body)
	var b transform.PreferencesBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if f.profiles[id] == nil || b.ProfileIDList.ID != id || f.prefDrop {
		return nil
	}
	if f.prefs == nil {
		f.prefs = map[string][]ohip.ProfilePreference{}
	}
	for _, c := range b.PreferenceCollections {
		for _, p := range c.Preference {
			global := p.Global != f.prefFlip // prefFlip: the cloud stores the other flag
			f.prefs[id] = append(f.prefs[id], ohip.ProfilePreference{PreferenceKey: ohip.PreferenceKey{Type: c.PreferenceType, Value: p.PreferenceValue}, Global: &global})
		}
	}
	return nil
}

func (f *fakeCloud) ItemAvailability(_ context.Context, start, end string, codes []string) (map[string]map[string]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.itemReads++
	out := map[string]map[string]int{}
	for _, c := range codes {
		if f.items != nil && f.items[c] == nil {
			continue // not sellable on reservations
		}
		days := map[string]int{}
		d, _ := time.Parse(time.DateOnly, start)
		last, _ := time.Parse(time.DateOnly, end)
		for ; !d.After(last); d = d.AddDate(0, 0, 1) {
			days[d.Format(time.DateOnly)] = 99
			if f.items != nil {
				days[d.Format(time.DateOnly)] = f.items[c][d.Format(time.DateOnly)]
			}
		}
		out[c] = days
	}
	return out, nil
}

func (f *fakeCloud) ReservationFixedCharges(_ context.Context, id string) ([]ohip.FixedChargeKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ohip.FixedChargeKey(nil), f.fixed[id]...), nil
}

func (f *fakeCloud) CreateFixedCharge(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fixedPosts++
	var err error
	lost := false
	if f.fixedErr != nil {
		err, lost = f.fixedErr(f.fixedPosts)
	}
	if err != nil && !lost {
		return err
	}
	var b transform.FixedChargeRequest
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if _, ok := f.reservations[id]; !ok || f.fixedDrop {
		return err
	}
	if f.fixed == nil {
		f.fixed = map[string][]ohip.FixedChargeKey{}
	}
	f.fixed[id] = append(f.fixed[id], fixedChargeKey(b))
	return err
}

func (f *fakeCloud) ReservationRouting(_ context.Context, id string) ([]ohip.RoutedFolio, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routeReads++
	return append([]ohip.RoutedFolio(nil), f.routing[id]...), nil
}

func (f *fakeCloud) CreateRouting(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routePosts++
	var err error
	lost := false
	if f.routeErr != nil {
		err, lost = f.routeErr(f.routePosts)
	}
	if err != nil && !lost {
		return err
	}
	if bytes.Contains(body, []byte(`"room":`)) {
		// Room routing (phase 17l): stored when the target exists and guestNameId is its guest.
		var r transform.RoomRoutingRequest
		if e := json.Unmarshal(body, &r); e != nil {
			return e
		}
		rm := r.Criteria.Room
		f.roomRoutingBodies = append(f.roomRoutingBodies, string(body))
		if t, ok := f.stays[rm.ReservationNameID.ID]; ok && t.Guest == rm.GuestNameID.ID && r.Criteria.ReservationID.ID == id && len(rm.Instructions) > 0 && !f.routeDrop {
			f.routing[id] = append(f.routing[id], ohip.RoutedFolio{ToReservation: rm.ReservationNameID.ID})
		}
		return err
	}
	var b transform.RoutingRequest
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	fo := b.Criteria.Folio
	// Like UAT: without the guest or the weekday flags nothing is stored, and no error.
	if b.Criteria.ReservationID.ID != id || len(fo.Instructions) == 0 || len(fo.GuestInfo.ProfileIDList) != 1 || f.profiles[fo.PayeeInfo.PayeeID.ID] == nil ||
		f.profiles[fo.GuestInfo.ProfileIDList[0].ID] == nil || !fo.Instructions[0].Duration.Monday || fo.Instructions[0].Duration.Daily {
		return nil
	}
	if f.routeDrop {
		return nil
	}
	f.routing[id] = append(f.routing[id], ohip.RoutedFolio{PayeeID: b.Criteria.Folio.PayeeInfo.PayeeID.ID, Window: b.Criteria.Folio.FolioWindowNo})
	return err
}

func postOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	o := options(t, 4, nil)
	profile := o.Profile
	profile.ARAddressType = "AR ADDRESS"
	ropt := o.Reservation
	ropt.HasToken = func(string, string) bool { return false } // no token file
	return PostOptions{
		Profile: profile, Reservation: ropt, Block: o.Block, Workers: 4, Store: st, Cloud: cloud,
		MatchFields: config.AllMatchFields, ARAccounts: true, ARType: "DFT", CreateEmbedded: true,
		VerifyDelays: []time.Duration{0, 0},
	}
}

func openStore(t *testing.T, path string) *store.Store {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func profileFiles(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(testdata, "samples", "profile", "*.xml"))
	if len(files) != 40 {
		t.Fatalf("%d profile samples", len(files))
	}
	return files
}

// TestPostNoDuplicates: acceptance check "re-run creates no duplicates". The first run
// creates every valid profile and the five AR accounts; a re-run with the store skips them
// without a call; a run with a fresh store finds every profile by the duplicate search.
func TestPostNoDuplicates(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := profileFiles(t)
	dir := t.TempDir()

	st := openStore(t, filepath.Join(dir, "a", "store.db"))
	first, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	p := first.Profiles
	if p.Created == 0 || p.Created+p.Invalid != 40 || p.Failed+p.Unfinished+p.Matched+p.Skipped != 0 || cloud.creates != p.Created {
		t.Fatalf("first run %+v, %d creates; problems %v", p, cloud.creates, errorsOf(first.Problems))
	}
	if first.ARAccounts != (ARCounts{Created: 5}) || cloud.arPosts != 5 {
		t.Errorf("AR accounts %+v, %d posts", first.ARAccounts, cloud.arPosts)
	}
	for _, a := range cloud.accounts {
		if _, ok := cloud.profiles[a.ProfileID]; !ok {
			t.Errorf("AR account %s on unknown profile %q", a.AccountNo, a.ProfileID)
		}
	}

	searches := cloud.searches
	again, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if again.Profiles.Skipped != p.Created || again.Profiles.Created != 0 || again.ARAccounts.Existing != 5 || cloud.creates != p.Created || cloud.arPosts != 5 || cloud.searches != searches {
		t.Errorf("re-run %+v %+v: %d creates, %d AR posts, %d new searches", again.Profiles, again.ARAccounts, cloud.creates, cloud.arPosts, cloud.searches-searches)
	}

	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	lost, err := Post(ctx, files, postOptions(t, fresh, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if lost.Profiles.Matched != p.Created || lost.Profiles.Created != 0 || lost.ARAccounts.Existing != 5 || cloud.creates != p.Created || cloud.arPosts != 5 {
		t.Errorf("fresh store %+v %+v: %d creates", lost.Profiles, lost.ARAccounts, cloud.creates)
	}
	if id, ok, _ := fresh.DstID(ctx, store.EntityProfile, "11214"); !ok || cloud.profiles[id] == nil {
		t.Errorf("11214 matched to %q", id)
	}
}

func errorsOf(is []Issue) []string {
	var out []string
	for _, i := range is {
		if i.Severity == "error" {
			out = append(out, i.SrcID+": "+i.Problem)
		}
	}
	return out
}

// copySamples copies sample profiles to a temp folder, so a test can change one.
func copySamples(t *testing.T, ids ...string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	var files []string
	for _, id := range ids {
		b, err := os.ReadFile(filepath.Join(testdata, "samples", "profile", id+".xml"))
		if err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, id+".xml")
		os.WriteFile(f, b, 0o644)
		files = append(files, f)
	}
	return dir, files
}

// TestPostLostAnswer: a create whose answer is lost (timeout, 5xx) is verified by the search
// and not sent again.
func TestPostLostAnswer(t *testing.T) {
	cloud := newFakeCloud()
	cloud.createErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postProfile", Status: 502}, true
		}
		return nil, false
	}
	_, files := copySamples(t, "42467")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(context.Background(), files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ := st.Get(context.Background(), store.EntityProfile, "42467", store.StepCreate)
	if res.Profiles.Created != 1 || cloud.creates != 1 || len(cloud.profiles) != 1 || j.Status != store.Done || j.Attempt != 2 {
		t.Errorf("profiles %+v, %d creates, job %+v", res.Profiles, cloud.creates, j)
	}
}

// TestPostUnknownThenResume: a lost answer with nothing created is searched for twice, never
// created again in the run (phase 32k); the job stays inflight and the next run searches first
// and creates once.
func TestPostUnknownThenResume(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.createErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), false }
	_, files := copySamples(t, "42467")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityProfile, "42467", store.StepCreate)
	if res.Profiles.Unfinished != 1 || cloud.creates != 1 || j.Status != store.Inflight || j.NextAction() != store.ActionVerifyThenCreate {
		t.Fatalf("profiles %+v, %d creates, job %+v", res.Profiles, cloud.creates, j)
	}
	cloud.createErr = nil
	searches := cloud.searches
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles.Created != 1 || cloud.creates != 2 || cloud.searches != searches+1 || len(cloud.profiles) != 1 {
		t.Errorf("resume %+v, %d creates", res.Profiles, cloud.creates)
	}
}

// TestPostRejectedThenFixed: a definite rejection fails the job; every re-run searches and
// sends it again, unchanged export or not (the fix may be in OPERA Cloud or the mapping).
func TestPostRejectedThenFixed(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.createErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postProfile", Status: 400, Detail: "Invalid value of: givenName card 4111111111111111"}, false
	}
	_, files := copySamples(t, "42467")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityProfile, "42467", store.StepCreate)
	if res.Profiles.Failed != 1 || cloud.creates != 1 || j.Status != store.Failed || strings.Contains(j.LastError, "4111111111111111") {
		t.Fatalf("profiles %+v, job %+v", res.Profiles, j)
	}
	for _, i := range res.Problems {
		if strings.Contains(i.Problem, "4111111111111111") {
			t.Errorf("problem keeps a card number: %s", i.Problem)
		}
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles.Failed != 1 || cloud.creates != 2 {
		t.Errorf("unchanged re-run %+v, %d creates", res.Profiles, cloud.creates)
	}
	cloud.createErr = nil // fixed in OPERA Cloud; the export is the same
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if j, _, _ := st.Get(ctx, store.EntityProfile, "42467", store.StepCreate); res.Profiles.Created != 1 || cloud.creates != 3 || j.Status != store.Done || j.DstID == "" {
		t.Errorf("after fix %+v, %d creates, job %+v", res.Profiles, cloud.creates, j)
	}
	// Done is never sent again. A file that changed only cosmetically: with Update changed
	// records = No it is set aside on its file hash alone (no transform, phase 19); with Yes it
	// is the version in the cloud already, skipped without a word.
	os.WriteFile(files[0], append(mustRead(t, files[0]), '\n'), 0o644)
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Changed != 1 || res.Files[files[0]] != FileUpdate || cloud.creates != 3 {
		t.Errorf("cosmetic change, No: %+v changed %d, %v", res.Profiles, res.Changed, res.Problems)
	}
	yes := postOptions(t, st, cloud)
	yes.UpdateChanged = true
	res, _ = Post(ctx, files, yes)
	if res.Profiles.Skipped != 1 || res.Changed != 0 || res.Files[files[0]] != FileSuccess || cloud.creates != 3 || hasProblem(res.Problems, "export changed since the profile was posted") {
		t.Errorf("cosmetic change, Yes: %+v, %v", res.Profiles, res.Problems)
	}
	// A real change with Update changed records = No: the file is set aside into UPDATE.
	os.WriteFile(files[0], []byte(strings.Replace(string(mustRead(t, files[0])), "<nameSur>ZZ - Lost Interface Room", "<nameSur>ZZ - Lost Interface Room B", 1)), 0o644)
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Changed != 1 || res.Files[files[0]] != FileUpdate || cloud.creates != 3 || !hasProblem(res.Problems, "moved to UPDATE") {
		t.Errorf("changed after done %+v changed %d, %v", res.Profiles, res.Changed, res.Problems)
	}
}

// TestPostFailedButInCloud: OPERA answered with a refusal but stored the profile; the next
// run finds it before sending, records it done with its cloud ID and creates nothing.
func TestPostFailedButInCloud(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.createErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postProfile", Status: 400, Detail: "refused"}, true
	}
	_, files := copySamples(t, "42467")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); res.Profiles.Failed != 1 || len(cloud.profiles) != 1 {
		t.Fatalf("first run %+v, %d in cloud", res.Profiles, len(cloud.profiles))
	}
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityProfile, "42467", store.StepCreate)
	if res.Profiles.Matched != 1 || cloud.creates != 1 || len(cloud.profiles) != 1 || j.Status != store.Done || cloud.profiles[j.DstID] == nil {
		t.Errorf("re-run %+v, %d creates, job %+v", res.Profiles, cloud.creates, j)
	}
}

func hasProblem(is []Issue, sub string) bool {
	for _, i := range is {
		if strings.Contains(i.Problem, sub) {
			return true
		}
	}
	return false
}

// seedCopies posts the sample once through a throw-away store, then leaves n copies of the
// stored profile in the fake cloud (IDs 100, 101, ...), each changed by change.
func seedCopies(t *testing.T, files []string, n int, change func(i int, m map[string]any)) *fakeCloud {
	t.Helper()
	cloud := newFakeCloud()
	Post(context.Background(), files, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "seed.db")), cloud))
	var raw json.RawMessage
	for _, r := range cloud.profiles {
		raw = r
	}
	cloud.profiles = map[string]json.RawMessage{}
	for i := 0; i < n; i++ {
		var m map[string]any
		json.Unmarshal(raw, &m)
		change(i, m)
		b, _ := json.Marshal(m)
		cloud.profiles[fmt.Sprint(100+i)] = b
	}
	cloud.creates = 0
	return cloud
}

// TestPostMatchRules: an exact cloud copy is used; a near copy (other email, or one more
// phone in the cloud) is a different profile; two exact copies are no longer an error
// (phase 22a): one of them is used. 49463 is the guest sample with an email, phone and birth
// date in its body.
func TestPostMatchRules(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	same := func(int, map[string]any) {}
	otherEmail := func(_ int, m map[string]any) {
		m["emails"] = map[string]any{"emailInfo": []any{map[string]any{"email": map[string]any{"emailAddress": "someone.else@example.com"}}}}
	}
	extraPhone := func(_ int, m map[string]any) {
		tel := m["telephones"].(map[string]any)
		tel["telephoneInfo"] = append(tel["telephoneInfo"].([]any), map[string]any{"telephone": map[string]any{"phoneNumber": "+1 555 0100"}})
	}

	tests := []struct {
		name    string
		copies  int
		change  func(int, map[string]any)
		want    PostCounts
		creates int
	}{
		{"exact copy", 1, same, PostCounts{Matched: 1}, 0},
		{"other email", 1, otherEmail, PostCounts{Created: 1}, 1},
		{"one more phone in the cloud", 1, extraPhone, PostCounts{Created: 1}, 1},
		{"two exact copies", 2, same, PostCounts{Matched: 1}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := seedCopies(t, files, tt.copies, tt.change)
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			res, _ := Post(ctx, files, postOptions(t, st, cloud))
			if res.Profiles != tt.want || cloud.creates != tt.creates {
				t.Errorf("profiles %+v, %d creates; %v", res.Profiles, cloud.creates, errorsOf(res.Problems))
			}
		})
	}
}

// TestMatchLowestID: three cloud profiles equal in every identity field and with no stay
// history: the lowest profile ID is used, saved as a match, and the others are named.
func TestMatchLowestID(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 3, func(int, map[string]any) {})
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Matched: 1}) || cloud.creates != 0 || len(errorsOf(res.Problems)) != 0 {
		t.Fatalf("profiles %+v, %d creates; %v", res.Profiles, cloud.creates, errorsOf(res.Problems))
	}
	if id, _, _ := st.DstID(ctx, store.EntityProfile, "49463"); id != "100" {
		t.Errorf("matched to %q, want 100", id)
	}
	if !hasProblem(res.Problems, "matched 1 of 3 cloud profiles equal in every identity field; the others: 101, 102") {
		t.Errorf("problems %v", res.Problems)
	}
	if cloud.profileStayReads != 3 {
		t.Errorf("%d stay history reads, want 3", cloud.profileStayReads)
	}
}

// TestMatchPicksStayHistory: of the profiles still tied, the one holding the most stay
// history is used, not the oldest.
func TestMatchPicksStayHistory(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 3, func(int, map[string]any) {})
	cloud.stayCounts = map[string]int{"101": 1, "102": 4}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Matched: 1}) || cloud.creates != 0 {
		t.Fatalf("profiles %+v, %d creates; %v", res.Profiles, cloud.creates, errorsOf(res.Problems))
	}
	if id, _, _ := st.DstID(ctx, store.EntityProfile, "49463"); id != "102" {
		t.Errorf("matched to %q, want 102", id)
	}
	if !hasProblem(res.Problems, "the others: 101, 100") {
		t.Errorf("problems %v", res.Problems)
	}
}

// TestRankBeforeStayHistory: a profile closer to V5 on title, language or nationality wins
// before the stay history is read at all.
func TestRankBeforeStayHistory(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 2, func(i int, m map[string]any) {
		if i == 0 {
			m["customer"].(map[string]any)["nationality"] = "ZZ"
		}
	})
	cloud.stayCounts = map[string]int{"100": 9}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if id, _, _ := st.DstID(ctx, store.EntityProfile, "49463"); id != "101" || res.Profiles.Matched != 1 || cloud.profileStayReads != 0 {
		t.Errorf("matched to %q (want 101), %+v, %d stay history reads", id, res.Profiles, cloud.profileStayReads)
	}
}

// TestCreatedBesideSameName: no cloud profile matches but the search found profiles of that
// name: the profile is created and a warning names them (the hotel's merge list).
func TestCreatedBesideSameName(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 2, func(_ int, m map[string]any) { delete(m, "emails") })
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Created: 1}) || cloud.creates != 1 {
		t.Fatalf("profiles %+v, %d creates; %v", res.Profiles, cloud.creates, errorsOf(res.Problems))
	}
	if !hasProblem(res.Problems, "created beside 2 cloud profile(s) found by the same search that differ in an identity field: ") {
		t.Errorf("problems %v", res.Problems)
	}
}

// TestMatchComparesUDFs (phase 49): a cloud profile equal in every identity field but one UDF
// value is another profile: created beside it; beside an exact copy, the copy is used. 49463
// sends UDFC10 = 49463.
func TestMatchComparesUDFs(t *testing.T) {
	ctx := context.Background()
	otherUDF := func(m map[string]any) {
		m["userDefinedFields"] = map[string]any{"characterUDFs": []any{map[string]any{"name": "UDFC10", "value": "49464"}}}
	}
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 1, func(_ int, m map[string]any) { otherUDF(m) })
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Created: 1}) || cloud.creates != 1 {
		t.Fatalf("other UDF: profiles %+v, %d creates; %v", res.Profiles, cloud.creates, errorsOf(res.Problems))
	}
	if !hasProblem(res.Problems, "created beside 1 cloud profile(s) found by the same search that differ in an identity field: 100") {
		t.Errorf("problems %v", res.Problems)
	}

	_, files = copySamples(t, "49463")
	cloud = seedCopies(t, files, 2, func(i int, m map[string]any) {
		if i == 0 {
			otherUDF(m)
		}
	})
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if id, _, _ := st.DstID(ctx, store.EntityProfile, "49463"); id != "101" || res.Profiles != (PostCounts{Matched: 1}) || cloud.creates != 0 {
		t.Errorf("matched to %q (want 101), %+v, %d creates", id, res.Profiles, cloud.creates)
	}
}

// TestPostSameIdentityTwice: two V5 profiles with one identity in one run give two cloud
// profiles, whatever the worker timing, also without the V5 ID stamp (phase 61b, user 2026-12-22;
// one shared profile before).
func TestPostSameIdentityTwice(t *testing.T) {
	dir, files := copySamples(t, "42467")
	b := strings.Replace(string(mustRead(t, files[0])), "<mfResortProfileID>42467<", "<mfResortProfileID>99999<", 1)
	if !strings.Contains(b, "99999") {
		t.Fatal("sample has no mfResortProfileID 42467")
	}
	twin := filepath.Join(dir, "99999.xml")
	os.WriteFile(twin, []byte(b), 0o644)
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), append(files, twin), postOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Created: 2}) || cloud.creates != 2 {
		t.Errorf("profiles %+v, %d creates", res.Profiles, cloud.creates)
	}
}

func TestPostARAccountRules(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "11214") // CORPORATE, mfARNumber CC0001

	t.Run("body references profile and address", func(t *testing.T) {
		cloud := newFakeCloud()
		res, _ := Post(ctx, files, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud))
		if res.ARAccounts.Created != 1 || len(cloud.arBodies) != 1 {
			t.Fatalf("%+v", res.ARAccounts)
		}
		b := cloud.arBodies[0]
		for _, want := range []string{`"address":{"id":"ADDR2","type":"Address"}`, `"profileId":{"id":"901","idContext":"OPERA","type":"Profile"}`, `"accountNo":"CC0001"`, `"type":"DFT"`} {
			if !strings.Contains(b, want) {
				t.Errorf("AR body lacks %s:\n%s", want, b)
			}
		}
	})
	t.Run("no AR address on the cloud profile", func(t *testing.T) {
		cloud := newFakeCloud()
		opt := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud)
		opt.Profile.ARAddressType = "" // created without the AR address copy ...
		res, _ := Post(ctx, files, opt)
		if res.ARAccounts != (ARCounts{Failed: 1}) || cloud.arPosts != 0 || !hasProblem(res.Problems, "has no  address") {
			t.Errorf("%+v, %d posts, %v", res.ARAccounts, cloud.arPosts, errorsOf(res.Problems))
		}
	})
	t.Run("owned by another profile", func(t *testing.T) {
		cloud := newFakeCloud()
		cloud.accounts = []ohip.ARAccount{{ID: "1", AccountNo: "CC0001", ProfileID: "555"}}
		res, _ := Post(ctx, files, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud))
		if res.Profiles.Created != 1 || res.ARAccounts != (ARCounts{Failed: 1}) || cloud.arPosts != 0 || !hasProblem(res.Problems, "belongs to cloud profile 555") {
			t.Errorf("%+v %+v %v", res.Profiles, res.ARAccounts, res.Problems)
		}
		// The profile is created, its AR account was refused: Pending (phase 39b).
		if res.Files[files[0]] != FilePending {
			t.Errorf("file %v", res.Files)
		}
	})
	t.Run("lost answer verified", func(t *testing.T) {
		cloud := newFakeCloud()
		cloud.arErr = func(n int) (error, bool) { return errors.New("timeout"), n == 1 }
		res, _ := Post(ctx, files, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud))
		if res.ARAccounts != (ARCounts{Created: 1}) || cloud.arPosts != 1 || len(cloud.accounts) != 1 {
			t.Errorf("%+v, %d posts", res.ARAccounts, cloud.arPosts)
		}
	})
	t.Run("rejected", func(t *testing.T) {
		cloud := newFakeCloud()
		cloud.arErr = func(int) (error, bool) {
			return &ohip.HTTPError{Op: "postAccount", Status: 400, Detail: "Invalid account type"}, false
		}
		st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
		res, _ := Post(ctx, files, postOptions(t, st, cloud))
		j, _, _ := st.Get(ctx, store.EntityProfile, "11214", store.StepARAccount)
		if res.Profiles.Created != 1 || res.ARAccounts != (ARCounts{Failed: 1}) || j.Status != store.Failed {
			t.Errorf("%+v %+v job %+v", res.Profiles, res.ARAccounts, j)
		}
	})
	t.Run("setting off", func(t *testing.T) {
		cloud := newFakeCloud()
		opt := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud)
		opt.ARAccounts = false
		res, _ := Post(ctx, files, opt)
		if res.ARAccounts != (ARCounts{}) || cloud.arPosts != 0 {
			t.Errorf("%+v, %d posts", res.ARAccounts, cloud.arPosts)
		}
	})
}

// TestPostAddMissingARAddress (phase 53): a profile already in the cloud without the AR address
// (matched, or posted before it was sent) gets the V5 primary address added as one with an
// additive putProfile sent once, then its AR account; a later post retries a failed AR step.
func TestPostAddMissingARAddress(t *testing.T) {
	ctx := context.Background()
	// setup posts 11214 without AR accounts, then takes the AR address off the cloud profile.
	setup := func(t *testing.T) (*fakeCloud, *store.Store, []string) {
		_, files := copySamples(t, "11214") // CORPORATE, mfARNumber CC0001
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
		opt := postOptions(t, st, cloud)
		opt.ARAccounts = false
		if res, _ := Post(ctx, files, opt); res.Profiles.Created != 1 {
			t.Fatalf("setup: %+v %v", res.Profiles, errorsOf(res.Problems))
		}
		for id, raw := range cloud.profiles {
			var m map[string]any
			json.Unmarshal(raw, &m)
			a := m["addresses"].(map[string]any)
			var keep []any
			for _, ai := range a["addressInfo"].([]any) {
				if ai.(map[string]any)["address"].(map[string]any)["type"] != "AR ADDRESS" {
					keep = append(keep, ai)
				}
			}
			a["addressInfo"] = keep
			cloud.profiles[id], _ = json.Marshal(m)
		}
		return cloud, st, files
	}
	post := func(t *testing.T, cloud *fakeCloud, st *store.Store, files []string, add bool) *PostResult {
		opt := postOptions(t, st, cloud)
		opt.AddARAddress = add
		res, _ := Post(ctx, files, opt)
		return res
	}

	t.Run("added, then the account", func(t *testing.T) {
		cloud, st, files := setup(t)
		res := post(t, cloud, st, files, true)
		if res.ARAccounts != (ARCounts{Created: 1}) || cloud.profilePuts != 1 || len(cloud.arBodies) != 1 {
			t.Fatalf("%+v, %d puts; %v", res.ARAccounts, cloud.profilePuts, errorsOf(res.Problems))
		}
		put := cloud.profilePutBodies[0]
		for _, want := range []string{`"type":"AR ADDRESS"`, `"primaryInd":false`, `"profileIdList":[{"id":"901"`} {
			if !strings.Contains(put, want) {
				t.Errorf("putProfile lacks %s:\n%s", want, put)
			}
		}
		if strings.Contains(put, `"id":"ADDR`) || !cloud.profilePutOnce[0] {
			t.Errorf("the add must carry no address id and be sent once: %v\n%s", cloud.profilePutOnce, put)
		}
		if !strings.Contains(cloud.arBodies[0], `"address":{"id":"ADDR`) {
			t.Errorf("AR body must point at the added address:\n%s", cloud.arBodies[0])
		}
		if !hasProblem(res.Problems, "had no AR ADDRESS address: added from the V5 primary address") {
			t.Errorf("problems %v", res.Problems)
		}
		// A re-post finds the account done: nothing sent.
		if res = post(t, cloud, st, files, true); cloud.profilePuts != 1 || cloud.arPosts != 1 {
			t.Errorf("re-post sent %d puts, %d AR posts", cloud.profilePuts, cloud.arPosts)
		}
	})
	t.Run("setting off, then on: the failed step is retried", func(t *testing.T) {
		cloud, st, files := setup(t)
		res := post(t, cloud, st, files, false)
		if res.ARAccounts != (ARCounts{Failed: 1}) || cloud.profilePuts != 0 || !hasProblem(res.Problems, "has no AR ADDRESS address; AR account not created") {
			t.Fatalf("off: %+v, %d puts; %v", res.ARAccounts, cloud.profilePuts, errorsOf(res.Problems))
		}
		if res = post(t, cloud, st, files, true); res.ARAccounts != (ARCounts{Created: 1}) || cloud.profilePuts != 1 {
			t.Errorf("retry: %+v, %d puts; %v", res.ARAccounts, cloud.profilePuts, errorsOf(res.Problems))
		}
	})
	t.Run("lost answer, address stored", func(t *testing.T) {
		cloud, st, files := setup(t)
		cloud.profilePutErr = func(int) (error, bool) { return errors.New("timeout"), true }
		res := post(t, cloud, st, files, true)
		if res.ARAccounts != (ARCounts{Created: 1}) || cloud.profilePuts != 1 {
			t.Errorf("%+v, %d puts; %v", res.ARAccounts, cloud.profilePuts, errorsOf(res.Problems))
		}
	})
	t.Run("lost answer, not stored: unfinished, added next run", func(t *testing.T) {
		cloud, st, files := setup(t)
		cloud.profilePutErr = func(n int) (error, bool) {
			if n == 1 {
				return errors.New("timeout"), false
			}
			return nil, false
		}
		res := post(t, cloud, st, files, true)
		if res.ARAccounts != (ARCounts{Unfinished: 1}) || cloud.profilePuts != 1 || cloud.arPosts != 0 {
			t.Fatalf("%+v, %d puts, %d AR posts; %v", res.ARAccounts, cloud.profilePuts, cloud.arPosts, errorsOf(res.Problems))
		}
		if res = post(t, cloud, st, files, true); res.ARAccounts != (ARCounts{Created: 1}) || cloud.profilePuts != 2 {
			t.Errorf("next run: %+v, %d puts; %v", res.ARAccounts, cloud.profilePuts, errorsOf(res.Problems))
		}
	})
	// Phase 53b: a V5 profile without any address gets the one-line placeholder; "" = none.
	noAddress := func(t *testing.T) []string {
		_, files := copySamples(t, "11214")
		b := regexp.MustCompile(`(?s)<PostalAddresses>.*</PostalAddresses>`).ReplaceAll(mustRead(t, files[0]), nil)
		if bytes.Contains(b, []byte("PostalAddress")) {
			t.Fatal("sample still has an address")
		}
		os.WriteFile(files[0], b, 0o644)
		return files
	}
	t.Run("V5 without an address: placeholder added", func(t *testing.T) {
		files := noAddress(t)
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
		opt := postOptions(t, st, cloud)
		opt.AddARAddress, opt.ARPlaceholderText = true, "Update missing AR address"
		res, _ := Post(ctx, files, opt)
		if res.Profiles.Created != 1 || res.ARAccounts != (ARCounts{Created: 1}) || cloud.profilePuts != 1 {
			t.Fatalf("%+v %+v, %d puts; %v", res.Profiles, res.ARAccounts, cloud.profilePuts, errorsOf(res.Problems))
		}
		put := cloud.profilePutBodies[0]
		for _, want := range []string{`"addressLine":["Update missing AR address"]`, `"type":"AR ADDRESS"`, `"primaryInd":false`} {
			if !strings.Contains(put, want) {
				t.Errorf("putProfile lacks %s:\n%s", want, put)
			}
		}
		if strings.Contains(put, "cityName") || strings.Contains(put, "country") || !cloud.profilePutOnce[0] {
			t.Errorf("the placeholder holds the line only and is sent once: %v\n%s", cloud.profilePutOnce, put)
		}
		if !strings.Contains(cloud.arBodies[0], `"address":{"id":"ADDR`) {
			t.Errorf("AR body must point at the placeholder:\n%s", cloud.arBodies[0])
		}
		if !hasProblem(res.Problems, `V5 has none: placeholder "Update missing AR address" added; complete it in OPERA Cloud`) {
			t.Errorf("problems %v", res.Problems)
		}
		if Post(ctx, files, opt); cloud.profilePuts != 1 || cloud.arPosts != 1 {
			t.Errorf("re-post sent %d puts, %d AR posts", cloud.profilePuts, cloud.arPosts)
		}
	})
	t.Run("V5 without an address, no placeholder: failed", func(t *testing.T) {
		files := noAddress(t)
		cloud := newFakeCloud()
		opt := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud)
		opt.AddARAddress, opt.ARPlaceholderText = true, ""
		res, _ := Post(ctx, files, opt)
		if res.ARAccounts != (ARCounts{Failed: 1}) || cloud.profilePuts != 0 || !hasProblem(res.Problems, "the V5 profile has no address to add as one") {
			t.Errorf("%+v, %d puts; %v", res.ARAccounts, cloud.profilePuts, errorsOf(res.Problems))
		}
	})
	t.Run("refused", func(t *testing.T) {
		cloud, st, files := setup(t)
		cloud.profilePutErr = func(int) (error, bool) {
			return &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "Invalid address type"}, false
		}
		res := post(t, cloud, st, files, true)
		if res.ARAccounts != (ARCounts{Failed: 1}) || cloud.arPosts != 0 || !hasProblem(res.Problems, "adding the AR ADDRESS address to cloud profile 901") {
			t.Errorf("%+v, %d AR posts; %v", res.ARAccounts, cloud.arPosts, errorsOf(res.Problems))
		}
	})
}

// TestPostInvalidNotSent: a profile with error problems is not sent and leaves no job.
func TestPostInvalidNotSent(t *testing.T) {
	dir, files := copySamples(t, "42467")
	bad := filepath.Join(dir, "bad.xml")
	b := strings.Replace(string(mustRead(t, files[0])), `profileType="GUEST"`, `profileType="ALIEN"`, 1)
	b = strings.Replace(b, "<mfResortProfileID>42467<", "<mfResortProfileID>77777<", 1)
	os.WriteFile(bad, []byte(b), 0o644)
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), []string{bad}, postOptions(t, st, cloud))
	if _, ok, _ := st.Get(context.Background(), store.EntityProfile, "77777", store.StepCreate); ok || res.Profiles.Invalid != 1 || cloud.creates+cloud.searches != 0 {
		t.Errorf("invalid profile: %+v, job made %v, %d calls", res.Profiles, ok, cloud.creates+cloud.searches)
	}
}
