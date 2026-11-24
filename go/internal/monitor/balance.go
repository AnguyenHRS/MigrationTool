package monitor

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5avail"
	"oxi2ohip/internal/v5extract"
)

// Availability balance (phase 20g2, decisions.md 2026-11-07 and 2026-11-09): every room night
// of difference between OPERA Cloud and V5 (OPERA Cloud minus V5, per cloud room type and night)
// is put under one cause. Hotel-level causes first (rooms per room type, out of order,
// overbooking, block rooms not picked up), then each reservation's signed effect under the first
// of its problems; what is left is "Not explained". Separately, the V5 check tells whether the
// extract explains the V5 report itself: rooms − out of order − room nights sold − block rooms
// not picked up = the V5 figure. Pure: the CLI reads the files and the store.

// Causes, hotel level first, then the reservation causes in the decided order.
const (
	CauseRooms       = "rooms"       // rooms per room type differ
	CauseOutOfOrder  = "outOfOrder"  // out of order rooms differ
	CauseOverbooking = "overbooking" // OPERA Cloud sells over its rooms (V5 never does: its figure never exceeds the rooms)
	CauseBlocks      = "blocks"      // rooms of deducting blocks not picked up differ
	CauseMissing     = "missing"     // not posted
	CauseExtra       = "extra"       // only in OPERA Cloud
	CauseCancelled   = "cancelled"   // cancelled in V5, still active in OPERA Cloud
	CauseRoomType    = "roomType"    // room type differs
	CauseDates       = "dates"       // dates differ
	CauseShare       = "share"       // share not joined
	CauseStatus      = "status"      // status differs (PROSPECT in V5, or a status that holds no room)
	CauseOther       = "other"       // posted and read back alike, yet takes rooms differently
)

// CauseOrder is the order the causes are listed in.
var CauseOrder = []string{CauseRooms, CauseOutOfOrder, CauseOverbooking, CauseBlocks, CauseMissing, CauseExtra,
	CauseCancelled, CauseRoomType, CauseDates, CauseShare, CauseStatus, CauseOther}

var causeLabels = map[string]string{
	CauseRooms: "Rooms per room type differ", CauseOutOfOrder: "Out of order rooms differ",
	CauseOverbooking: "Overbooking in OPERA Cloud", CauseBlocks: "Block rooms not picked up differ",
	CauseMissing: "Not posted", CauseExtra: "Only in OPERA Cloud", CauseCancelled: "Cancelled in V5, active in OPERA Cloud",
	CauseRoomType: "Room type differs", CauseDates: "Dates differ", CauseShare: "Share not joined",
	CauseStatus: "Status differs", CauseOther: "Other difference",
}

// deductingStatus is OPERA's default when the block status configuration is unknown: definite
// and actual blocks deduct, tentative and the rest do not (user, 2026-11-09).
func deductingStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "DEF", "ACT":
		return true
	}
	return false
}

// DeductingType tells whether OPERA Cloud's room status type of a block status takes rooms from
// availability (getNextBlockStatusCodes roomStatusType; UAT HRSSG: DEF DeductInv, ACT Actual).
func DeductingType(t string) bool {
	switch strings.ToUpper(strings.TrimSpace(t)) {
	case "DEDUCTINV", "ACTUAL":
		return true
	}
	return false
}

// V5Block is a V5 block's grid (from its OXI block file): rooms per V5 room type and night.
// CloudStatus and StatusType are the V5 status through BlockStatusMapping and OPERA Cloud's
// configured type of that status; when the type is known it decides whether the block deducts,
// else the cloud (or V5) status does: DEF and ACT.
type V5Block struct {
	Code            string
	Status          string // V5 mfBookingStatus
	ReservationType string // V5 mfReservationType (DBLK, TBLK)
	CloudStatus     string
	StatusType      string
	Grid            map[string]map[string]int
}

// Deducts tells whether the block takes its rooms not picked up from availability, and from what.
func (b V5Block) Deducts() (bool, string) {
	if b.StatusType != "" {
		return DeductingType(b.StatusType), "OPERA Cloud status configuration"
	}
	if b.CloudStatus != "" {
		return deductingStatus(b.CloudStatus), "status (DEF and ACT deduct)"
	}
	return deductingStatus(b.Status), "V5 status (DEF and ACT deduct)"
}

// BlockDecision tells for one V5 block whether the balance counts its rooms not picked up.
type BlockDecision struct {
	Code            string `json:"code"`
	V5Status        string `json:"v5Status"`
	ReservationType string `json:"reservationType,omitempty"`
	CloudStatus     string `json:"cloudStatus,omitempty"`
	StatusType      string `json:"statusType,omitempty"`
	Deducts         bool   `json:"deducts"`
	DecidedBy       string `json:"decidedBy"`
}

// BalanceInput is what the balance reads besides the availability comparison.
type BalanceInput struct {
	Availability AvailabilityInput // the report, mapping and OPERA Cloud figures of the comparison
	Extract      []v5extract.Reservation
	Jobs         []store.Job
	Readback     []store.Readback
	Ranges       []store.ReadbackRange // the reservation Refreshes
	RoomTypes    []v5avail.RoomType    // nil: rooms per room type unknown
	OutOfOrder   map[string]int        // V5 room type → out of order rooms on the V5 business date; nil: unknown
	Blocks       []V5Block             // nil: block grids unknown
	KeyColumn    string                // setting extractIdColumn ("" = detected, phase 37h)
}

// CellBalance is one cloud room type on one night: the difference and its causes.
type CellBalance struct {
	Night        string         `json:"night"`
	RoomType     string         `json:"roomType"`
	Diff         int            `json:"diff"`
	Causes       map[string]int `json:"causes"`
	NotExplained int            `json:"notExplained"`
}

// CauseTotal adds up one cause over the compared room nights.
type CauseTotal struct {
	Cause        string `json:"cause"`
	Label        string `json:"label"`
	Net          int    `json:"net"`        // OPERA Cloud minus V5
	RoomNights   int    `json:"roomNights"` // sizes added
	Reservations int    `json:"reservations,omitempty"`
}

// Effect is a run of nights where a reservation changes one cloud room type by Delta.
type Effect struct {
	RoomType string `json:"roomType"`
	From     string `json:"from"`
	To       string `json:"to"` // last night, inclusive
	Delta    int    `json:"delta"`
}

// BalanceReservation is a reservation behind a cause.
type BalanceReservation struct {
	Cause          string   `json:"cause"`
	V5ID           string   `json:"v5Id,omitempty"`
	V5Confirmation string   `json:"v5Confirmation,omitempty"`
	OCID           string   `json:"ocId,omitempty"`
	OCConfirmation string   `json:"ocConfirmation,omitempty"`
	Arrival        string   `json:"arrival"`
	Departure      string   `json:"departure"`
	RoomType       string   `json:"roomType"`
	Net            int      `json:"net"`
	Effects        []Effect `json:"effects"`
}

// V5CheckRow is a V5 room type and night where the extract does not give the report's figure.
type V5CheckRow struct {
	Night      string `json:"night"`
	RoomType   string `json:"roomType"` // V5 room type
	Report     int    `json:"report"`
	Rooms      int    `json:"rooms"`
	OutOfOrder int    `json:"outOfOrder"`
	Sold       int    `json:"sold"`
	Blocks     int    `json:"blocks"` // block rooms not picked up (0 when the grids are unknown)
	Computed   int    `json:"computed"`
	Remainder  int    `json:"remainder"` // report − computed
}

// V5Check tells whether the extract explains the V5 report.
type V5Check struct {
	Cells     int          `json:"cells"`
	Explained int          `json:"explained"`
	Remainder int          `json:"remainder"` // room nights not explained (sizes added)
	Rows      []V5CheckRow `json:"rows"`
}

// Known says which inputs the balance had.
type Known struct {
	RoomTypes  bool `json:"roomTypes"`
	OutOfOrder bool `json:"outOfOrder"`
	Blocks     bool `json:"blocks"`
	Details    bool `json:"details"` // OPERA Cloud's figures behind AvailableRooms were read
}

// Balance is the whole result.
type Balance struct {
	Known          Known                `json:"known"`
	V5BusinessDate string               `json:"v5BusinessDate"`
	Causes         []CauseTotal         `json:"causes"`
	NotExplained   int                  `json:"notExplained"` // sizes added
	Cells          []CellBalance        `json:"cells"`        // cells with a difference or a cause
	Reservations   []BalanceReservation `json:"reservations"`
	HeldByBlock    int                  `json:"heldByBlock"`      // not posted, room still held by its deducting block: no effect
	Blocks         []BlockDecision      `json:"blocks,omitempty"` // the V5 blocks and whether they deduct
	NotReadBack    int                  `json:"notReadBack"`      // posted, arrival not in a reservation Refresh: not counted
	V5Check        *V5Check             `json:"v5Check,omitempty"`
	Key            KeyChoice            `json:"key"` // the extract column the reservations were linked on
}

type key struct{ t, n string } // room type, night

// v5Counts tells whether a V5 status takes a room (PROSPECT does not, user 2026-11-09).
func v5Counts(status string) bool {
	switch strings.ToUpper(strings.ReplaceAll(status, " ", "")) {
	case "PROSPECT", "CANCELLED", "CANCELED", "NOSHOW", "WAITLIST", "CHECKEDOUT":
		return false
	}
	return true
}

// ocHolds tells whether an OPERA Cloud status takes a room from availability. Checked on UAT
// 2026-11-09: five Requested reservations on S1KB left all 6 rooms available, so Requested (like
// waitlisted and the statuses that hold nothing) takes no room.
func ocHolds(status string) bool {
	switch strings.ToUpper(strings.ReplaceAll(status, " ", "")) {
	case "REQUESTED", "WAITLISTED", "WAITLIST", "PROSPECT":
		return false
	}
	return active(status)
}

// stayNights lists the nights from arrival to the night before departure (day use: none).
func stayNights(arrival, departure string) []string {
	a, err1 := time.Parse(time.DateOnly, arrival)
	d, err2 := time.Parse(time.DateOnly, departure)
	if err1 != nil || err2 != nil {
		return nil
	}
	var out []string
	for n := a; n.Before(d); n = n.AddDate(0, 0, 1) {
		out = append(out, n.Format(time.DateOnly))
	}
	return out
}

// ComputeBalance explains the comparison a (from CompareAvailability on in.Availability).
func ComputeBalance(in BalanceInput, a AvailabilityResult) Balance {
	av := in.Availability
	b := Balance{Cells: []CellBalance{}, Reservations: []BalanceReservation{}, Causes: []CauseTotal{}}
	if av.Report != nil {
		b.V5BusinessDate = av.Report.First
	}
	b.Known = Known{RoomTypes: in.RoomTypes != nil, OutOfOrder: in.OutOfOrder != nil, Blocks: in.Blocks != nil}

	// Columns and cells of the comparison that OPERA Cloud figures exist for.
	columns := map[string]bool{}
	for _, c := range a.RoomTypes {
		columns[c.Code] = true
	}
	read := map[key]int{} // diff of every read cell
	for _, n := range a.Nights {
		for _, c := range n.Cells {
			if c.Diff != nil {
				read[key{c.RoomType, n.Night}] = *c.Diff
			}
		}
	}
	details := map[key]store.CloudAvailability{}
	for _, c := range av.Cloud {
		if c.Detail {
			details[key{c.RoomType, c.Night}] = c
			b.Known.Details = true
		}
	}
	pseudo := map[string]bool{}
	for _, rt := range in.RoomTypes {
		if rt.Pseudo {
			pseudo[rt.Code] = true
		}
	}
	// V5 room type → cloud room type, as the comparison resolved it.
	readTypes := map[string]bool{}
	for _, c := range av.Cloud {
		readTypes[c.RoomType] = true
	}
	inCloud := func(code string) bool { return readTypes[code] || (av.InCloud != nil && av.InCloud(code)) }
	cloudOf := func(v5 string) (string, bool) {
		if v5 == "" || pseudo[v5] {
			return "", false
		}
		code, problem := resolveRoomType(av.RoomTypes, v5, inCloud, av.UseDefault)
		return code, problem == "" && columns[code]
	}

	causes := map[key]map[string]int{}
	add := func(k key, cause string, d int) {
		if _, ok := read[k]; !ok || d == 0 {
			return
		}
		if causes[k] == nil {
			causes[k] = map[string]int{}
		}
		causes[k][cause] += d
	}

	// Hotel level.
	v5Rooms := map[string]int{} // cloud type → V5 rooms
	for _, rt := range in.RoomTypes {
		if t, ok := cloudOf(rt.Code); ok {
			v5Rooms[t] += rt.Rooms
		}
	}
	v5OOO := map[string]int{} // cloud type → V5 out of order on the V5 business date
	for v5, n := range in.OutOfOrder {
		if t, ok := cloudOf(v5); ok {
			v5OOO[t] += n
		}
	}
	for k := range read {
		d, ok := details[k]
		if !ok {
			continue
		}
		if b.Known.RoomTypes {
			add(k, CauseRooms, d.Physical-v5Rooms[k.t])
		}
		if b.Known.OutOfOrder {
			ooo := 0
			if k.n == b.V5BusinessDate {
				ooo = v5OOO[k.t]
			}
			add(k, CauseOutOfOrder, ooo-d.OutOfOrder)
		}
		add(k, CauseOverbooking, d.Overbooking)
	}

	// Reservations: what each takes in V5 and in OPERA Cloud.
	l := newLinker(in.Jobs, in.Readback)
	k := ChooseKey(in.Extract, in.Jobs, in.Readback, in.KeyColumn)
	b.Key = k
	ext := append([]v5extract.Reservation(nil), in.Extract...)
	sort.SliceStable(ext, func(i, j int) bool { return ext[i].ID < ext[j].ID })
	roomNight := map[key]string{} // (V5 room, night) → the share leg that takes it
	v5Takes := func(r v5extract.Reservation) (map[key]int, bool) {
		out := map[key]int{}
		t, ok := cloudOf(r.RoomType)
		if !ok || !v5Counts(r.Status) {
			return out, false
		}
		secondLeg := false
		for _, n := range stayNights(r.Arrival, r.Departure) {
			if r.Room != "" {
				rk := key{r.Room, n}
				if leg, taken := roomNight[rk]; taken && leg != r.ID {
					secondLeg = true
					continue // shares count once
				}
				roomNight[rk] = r.ID
			}
			out[key{t, n}]++
		}
		return out, secondLeg
	}
	ocTakes := func(rb store.Readback, joinedLeg bool) map[key]int {
		out := map[key]int{}
		if !ocHolds(rb.Status) || joinedLeg || !columns[rb.RoomType] {
			return out
		}
		for _, n := range stayNights(rb.Arrival, rb.Departure) {
			out[key{rb.RoomType, n}]++
		}
		return out
	}
	deducting := map[string]bool{}
	for _, bl := range in.Blocks {
		d, by := bl.Deducts()
		if d {
			deducting[strings.ToUpper(bl.Code)] = true
		}
		b.Blocks = append(b.Blocks, BlockDecision{Code: bl.Code, V5Status: bl.Status, ReservationType: bl.ReservationType,
			CloudStatus: bl.CloudStatus, StatusType: bl.StatusType, Deducts: d, DecidedBy: by})
	}
	totals := map[string]*CauseTotal{}
	inExtract := map[string]bool{}
	pickup := map[string]map[key]int{} // V5 block → (V5 type, night) → rooms picked up
	record := func(cause string, r BalanceReservation, eff map[key]int) {
		compared := map[key]int{} // only the room nights both sides were read for
		for k, d := range eff {
			if _, ok := read[k]; ok && d != 0 {
				compared[k] = d
				r.Net += d
				add(k, cause, d)
			}
		}
		if len(compared) == 0 {
			return
		}
		r.Cause = cause
		r.Effects = effects(compared)
		if totals[cause] == nil {
			totals[cause] = &CauseTotal{Cause: cause}
		}
		totals[cause].Reservations++
		b.Reservations = append(b.Reservations, r)
	}
	for _, r := range ext {
		inExtract[keyOf(k, r)] = true
		mine, secondLeg := v5Takes(r)
		if bc := strings.ToUpper(r.BlockCode); bc != "" && v5Counts(r.Status) {
			if pickup[bc] == nil {
				pickup[bc] = map[key]int{}
			}
			for _, n := range stayNights(r.Arrival, r.Departure) {
				pickup[bc][key{r.RoomType, n}]++
			}
		}
		job, hasJob, rb, hasRB := l.find(keyOf(k, r))
		row := BalanceReservation{V5ID: r.ID, V5Confirmation: r.Confirmation, Arrival: r.Arrival, Departure: r.Departure, RoomType: r.RoomType}
		if hasRB {
			row.OCID, row.OCConfirmation = rb.DstID, rb.Confirmation
		}
		if cancelled(r.Status) {
			if hasRB && active(rb.Status) {
				record(CauseCancelled, row, negate(ocTakes(rb, false)))
			}
			continue
		}
		if !hasRB {
			if hasJob && job.Status == store.Done && !store.Covered(in.Ranges, r.Arrival) {
				b.NotReadBack++
				continue
			}
			if deducting[strings.ToUpper(r.BlockCode)] {
				// The block still holds the room in OPERA Cloud: no effect (decisions.md
				// 2026-11-07); the block's own figure absorbs it below.
				for k, d := range mine {
					add(k, CauseBlocks, d)
				}
				b.HeldByBlock++
				continue
			}
			record(CauseMissing, row, mine)
			continue
		}
		joined := secondLeg && rb.Shared > 0
		eff := minus(mine, ocTakes(rb, joined))
		if len(eff) == 0 {
			continue
		}
		cause := CauseOther
		switch {
		case !codeMatches(av.RoomTypes, r.RoomType, rb.RoomType, av.UseDefault):
			cause = CauseRoomType
		case r.Arrival != rb.Arrival || r.Departure != rb.Departure:
			cause = CauseDates
		case (secondLeg && rb.Shared == 0) || (l.shares[keyOf(k, r)].Status != "" && l.shares[keyOf(k, r)].Status != store.Done):
			cause = CauseShare
		case v5Counts(r.Status) != ocHolds(rb.Status):
			cause = CauseStatus
		}
		record(cause, row, eff)
	}
	// Reservations no V5 line explains. A share in OPERA Cloud is one room for all its legs: legs
	// with the same stay and room type that share with k guests are grouped k+1 at a time (UAT
	// 2026-11-09: 2 pairs and 2 single stays took 4 rooms), only the first of a group takes it.
	var unlinked []store.Readback
	for _, rb := range in.Readback {
		if src := l.source(rb); src == "" || !inExtract[src] {
			unlinked = append(unlinked, rb)
		}
	}
	sort.SliceStable(unlinked, func(i, j int) bool { return unlinked[i].DstID < unlinked[j].DstID })
	legs := map[string]int{}
	for _, rb := range unlinked {
		joined := false
		if rb.Shared > 0 && ocHolds(rb.Status) {
			g := strings.Join([]string{rb.RoomType, rb.Arrival, rb.Departure, strconv.Itoa(rb.Shared)}, "|")
			joined = legs[g]%(rb.Shared+1) != 0
			legs[g]++
		}
		src := l.source(rb)
		row := BalanceReservation{V5ID: src, OCID: rb.DstID, OCConfirmation: rb.Confirmation, Arrival: rb.Arrival, Departure: rb.Departure, RoomType: rb.RoomType}
		if k.Column == KeyConfirmation { // the posted ID is the V5 confirmation at this hotel
			row.V5ID, row.V5Confirmation = "", src
		}
		cause := CauseExtra
		if _, posted := l.creates[src]; src != "" && posted {
			cause = CauseCancelled // posted by the tool, gone from the V5 extract
		}
		record(cause, row, negate(ocTakes(rb, joined)))
	}

	// Block rooms not picked up: V5 (grid − pickup, per deducting block) against OPERA Cloud.
	v5NPU := map[key]int{} // V5 type, night
	for _, bl := range in.Blocks {
		if !deducting[strings.ToUpper(bl.Code)] {
			continue
		}
		for t5, nights := range bl.Grid {
			for n, rooms := range nights {
				if left := rooms - pickup[strings.ToUpper(bl.Code)][key{t5, n}]; left > 0 {
					v5NPU[key{t5, n}] += left
				}
			}
		}
	}
	if b.Known.Blocks {
		cloudNPU := map[key]int{}
		for k, n := range v5NPU {
			if t, ok := cloudOf(k.t); ok {
				cloudNPU[key{t, k.n}] += n
			}
		}
		for k := range read {
			if d, ok := details[k]; ok {
				add(k, CauseBlocks, cloudNPU[k]-d.BlockNPU)
			}
		}
	}

	// Cells and totals.
	var keys []key
	for k := range read {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].n != keys[j].n {
			return keys[i].n < keys[j].n
		}
		return keys[i].t < keys[j].t
	})
	for _, k := range keys {
		cs := causes[k]
		for c, d := range cs {
			if d == 0 { // effects that cancel out (a reservation held by its block)
				delete(cs, c)
			}
		}
		if len(cs) == 0 {
			cs = nil
		}
		rest := read[k]
		for c, d := range cs {
			rest -= d
			if totals[c] == nil {
				totals[c] = &CauseTotal{Cause: c}
			}
			totals[c].Net += d
			totals[c].RoomNights += abs(d)
		}
		if read[k] == 0 && len(cs) == 0 {
			continue
		}
		if cs == nil {
			cs = map[string]int{}
		}
		b.NotExplained += abs(rest)
		b.Cells = append(b.Cells, CellBalance{Night: k.n, RoomType: k.t, Diff: read[k], Causes: cs, NotExplained: rest})
	}
	for _, c := range CauseOrder {
		if t := totals[c]; t != nil && (t.RoomNights > 0 || t.Reservations > 0) {
			t.Label = causeLabels[c]
			b.Causes = append(b.Causes, *t)
		}
	}
	sort.SliceStable(b.Reservations, func(i, j int) bool {
		if b.Reservations[i].Arrival != b.Reservations[j].Arrival {
			return b.Reservations[i].Arrival < b.Reservations[j].Arrival
		}
		return b.Reservations[i].V5ID+b.Reservations[i].OCID < b.Reservations[j].V5ID+b.Reservations[j].OCID
	})
	if b.Known.RoomTypes && av.Report != nil {
		b.V5Check = v5Check(in, av.Report, v5NPU)
	}
	return b
}

// v5Check compares the V5 report with rooms − out of order − room nights sold − block rooms
// not picked up, per V5 room type and night of the report (no mapping, no OPERA Cloud).
func v5Check(in BalanceInput, rep *v5avail.Report, npu map[key]int) *V5Check {
	rooms := map[string]int{}
	pseudo := map[string]bool{}
	for _, rt := range in.RoomTypes {
		rooms[rt.Code] = rt.Rooms
		pseudo[rt.Code] = rt.Pseudo
	}
	sold := map[key]int{}
	taken := map[key]bool{} // (room, night)
	ext := append([]v5extract.Reservation(nil), in.Extract...)
	sort.SliceStable(ext, func(i, j int) bool { return ext[i].ID < ext[j].ID })
	for _, r := range ext {
		if !v5Counts(r.Status) || pseudo[r.RoomType] {
			continue
		}
		for _, n := range stayNights(r.Arrival, r.Departure) {
			if r.Room != "" {
				if taken[key{r.Room, n}] {
					continue
				}
				taken[key{r.Room, n}] = true
			}
			sold[key{r.RoomType, n}]++
		}
	}
	c := &V5Check{Rows: []V5CheckRow{}}
	for _, n := range rep.Nights {
		if pseudo[n.RoomType] {
			continue
		}
		k := key{n.RoomType, n.Date}
		row := V5CheckRow{Night: n.Date, RoomType: n.RoomType, Report: n.Rooms, Rooms: rooms[n.RoomType], Sold: sold[k], Blocks: npu[k]}
		if n.Date == rep.First {
			row.OutOfOrder = in.OutOfOrder[n.RoomType]
		}
		row.Computed = row.Rooms - row.OutOfOrder - row.Sold - row.Blocks
		row.Remainder = row.Report - row.Computed
		c.Cells++
		if row.Remainder == 0 {
			c.Explained++
			continue
		}
		c.Remainder += abs(row.Remainder)
		c.Rows = append(c.Rows, row)
	}
	return c
}

func negate(m map[key]int) map[key]int {
	out := map[key]int{}
	for k, v := range m {
		out[k] = -v
	}
	return out
}

// minus is a − b without the zero entries.
func minus(a, b map[key]int) map[key]int {
	out := map[key]int{}
	for k, v := range a {
		out[k] += v
	}
	for k, v := range b {
		out[k] -= v
	}
	for k, v := range out {
		if v == 0 {
			delete(out, k)
		}
	}
	return out
}

// effects turns per-night changes into runs of consecutive nights per room type.
func effects(m map[key]int) []Effect {
	var ks []key
	for k, v := range m {
		if v != 0 {
			ks = append(ks, k)
		}
	}
	sort.Slice(ks, func(i, j int) bool {
		if ks[i].t != ks[j].t {
			return ks[i].t < ks[j].t
		}
		return ks[i].n < ks[j].n
	})
	out := []Effect{}
	for _, k := range ks {
		if last := len(out) - 1; last >= 0 && out[last].RoomType == k.t && out[last].Delta == m[k] && nextDay(out[last].To) == k.n {
			out[last].To = k.n
			continue
		}
		out = append(out, Effect{RoomType: k.t, From: k.n, To: k.n, Delta: m[k]})
	}
	return out
}

func nextDay(d string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}
