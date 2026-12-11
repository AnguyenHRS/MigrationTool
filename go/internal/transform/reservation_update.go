package transform

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// Reservation update (phase 19c, decisions.md 2026-10-31 and the user's 2026-11-02 choices): a
// reservation in the cloud whose export changed gets the whole V5 reservation with
// putReservation. The body follows Oracle's property samples ("put Reservation" for a note,
// "modify dates" for the room stay, "add a new trace", "add a package", "add preferences") and
// the spec example that sends a comment with its id to change it in place:
//   - roomStay is replaced as sent (UAT 2026-10-22: a field left out is cleared), so it is the
//     V5 room stay, plus every top-level field the cloud has and V5 does not (bookingMedium...);
//     a night without a V5 room keeps the cloud's room (a share leg gets it from the share step);
//   - reservationGuests is the whole list (the 18h template: the list replaces the cloud's);
//   - notes (type + title), traces (department + time) and alerts (code + area) carry the
//     cloud id: same content is not sent, new content goes with the id, a new one without;
//   - packages (code, then dates and quantity): new ones are added, a changed one goes with
//     its cloud internalId; preferences: only new ones are added;
//   - payment methods are sent only when the method of a folio window differs from the cloud;
//   - inventory items are not updated (a change is reported).
// A cloud record V5 no longer has is left, with a warning.

// PutReservationBody is the putReservation body: {"reservations":[{...}]}. The reservation is
// a map, so the room stay fields carried over from the cloud keep their getReservation shape.
type PutReservationBody struct {
	Reservations []map[string]any `json:"reservations"`
}

// Kinds of reservation sub-records, for CloudReservation.Records and the messages.
const (
	KindResNote  = "note"
	KindResTrace = "trace"
	KindResAlert = "alert"
)

// CloudReservation is what a reservation update needs from getReservation.
type CloudReservation struct {
	Status   string                   // reservationStatus
	Records  map[string][]CloudRecord // notes, traces, alerts, in cloud order
	Packages []CloudPackage
	// Preferences: "type|value", normalised.
	Preferences []string
	Payments    map[int]string // folio window -> payment method code
	Items       []string       // inventory items: "code|quantity|start|end"
	RoomStay    map[string]any // top-level room stay fields as read
	Arrival     string
	Departure   string
	Guarantee   string
	Room        string                // currentRoomInfo.roomId
	Nights      map[string]CloudNight // by date
	Guests      []string              // profile ids, the primary first
	// Blocks: the cloud block ID of each night in a block, by date (phase 58c).
	Blocks map[string]string
}

// CloudPackage is one reservation package as getReservation returns it.
type CloudPackage struct {
	InternalID json.Number
	Code       string
	Content    string // "start|end|quantity"
}

// CloudNight is what the read-back compares of one night.
type CloudNight struct {
	RatePlan, RoomType, Room string
	RoomTypeCharged          string // phase 42a: the room type the rate is charged on
	Market, Source           string // phase 43a: V5 holds them per night
	Amount                   float64
	Adults, Children         int
}

// ReservationUpdateExpect is what the read-back after the update checks.
type ReservationUpdateExpect struct {
	Arrival, Departure, Guarantee string
	Nights                        map[string]CloudNight
	NightRooms                    bool // V5 names a room: compare it
	Records                       map[string][]CloudRecord
	Counts                        map[string]int // notes, traces, alerts, packages after the update
	Packages                      []string       // package codes
	Preferences                   []string
	Payments                      map[int]string // only when sent
	PrimaryGuest                  string
}

type cloudReservationJSON struct {
	ReservationStatus string `json:"reservationStatus"`
	Comments          []struct {
		Comment ResComment `json:"comment"`
		ID      string     `json:"id"`
		Type    string     `json:"type"`
	} `json:"comments"`
	Traces []struct {
		ResTrace
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"traces"`
	Alerts []struct {
		ResAlert
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"alerts"`
	ReservationPackages []struct {
		ConsumptionDetails struct {
			DefaultQuantity json.Number `json:"defaultQuantity"`
		} `json:"consumptionDetails"`
		EndDate     string      `json:"endDate"`
		InternalID  json.Number `json:"internalId"`
		PackageCode string      `json:"packageCode"`
		StartDate   string      `json:"startDate"`
	} `json:"reservationPackages"`
	PreferenceCollection []struct {
		Preference []struct {
			PreferenceValue string `json:"preferenceValue"`
		} `json:"preference"`
		PreferenceType string `json:"preferenceType"`
	} `json:"preferenceCollection"`
	ReservationPaymentMethods []struct {
		FolioView     int    `json:"folioView"`
		PaymentMethod string `json:"paymentMethod"`
	} `json:"reservationPaymentMethods"`
	InventoryItems struct {
		Item []struct {
			Item     InventoryItemCode `json:"item"`
			Quantity int               `json:"quantity"`
			TimeSpan DateRange         `json:"timeSpan"`
		} `json:"item"`
	} `json:"inventoryItems"`
	ReservationGuests []struct {
		Primary     *bool `json:"primary"`
		ProfileInfo struct {
			ProfileIDList []IDRef `json:"profileIdList"`
		} `json:"profileInfo"`
	} `json:"reservationGuests"`
	RoomStay json.RawMessage `json:"roomStay"`
}

type cloudRoomStay struct {
	ArrivalDate     string `json:"arrivalDate"`
	DepartureDate   string `json:"departureDate"`
	CurrentRoomInfo struct {
		RoomID string `json:"roomId"`
	} `json:"currentRoomInfo"`
	Guarantee struct {
		GuaranteeCode string `json:"guaranteeCode"`
	} `json:"guarantee"`
	RoomRates []struct {
		End         string `json:"end"`
		GuestCounts struct {
			Adults   int `json:"adults"`
			Children int `json:"children"`
		} `json:"guestCounts"`
		MarketCode   string `json:"marketCode"`
		RatePlanCode string `json:"ratePlanCode"`
		SourceCode   string `json:"sourceCode"`
		Rates        struct {
			Rate []struct {
				Base struct {
					AmountBeforeTax float64 `json:"amountBeforeTax"`
				} `json:"base"`
				End   string `json:"end"`
				Start string `json:"start"`
			} `json:"rate"`
		} `json:"rates"`
		RoomID           string `json:"roomId"`
		RoomType         string `json:"roomType"`
		RoomTypeCharged  string `json:"roomTypeCharged"`
		Start            string `json:"start"`
		ReservationBlock *struct {
			BlockIDList []IDRef `json:"blockIdList"`
		} `json:"reservationBlock"`
	} `json:"roomRates"`
}

// ParseCloudReservation reads a getReservation reservation (ohip.ReservationForUpdate).
func ParseCloudReservation(raw json.RawMessage) (CloudReservation, error) {
	var r cloudReservationJSON
	if err := json.Unmarshal(raw, &r); err != nil {
		return CloudReservation{}, fmt.Errorf("getReservation answer: %w", err)
	}
	c := CloudReservation{Status: r.ReservationStatus, Records: map[string][]CloudRecord{}, Payments: map[int]string{}, Nights: map[string]CloudNight{}}
	for _, n := range r.Comments {
		c.Records[KindResNote] = append(c.Records[KindResNote], CloudRecord{ID: n.ID, Type: n.Type, Key: resNoteKey(n.Comment), Content: norm(n.Comment.Text.Value)})
	}
	for _, t := range r.Traces {
		c.Records[KindResTrace] = append(c.Records[KindResTrace], CloudRecord{ID: t.ID, Type: t.Type, Key: traceKey(t.ResTrace), Content: traceContent(t.ResTrace)})
	}
	for _, a := range r.Alerts {
		c.Records[KindResAlert] = append(c.Records[KindResAlert], CloudRecord{ID: a.ID, Type: a.Type, Key: alertKey(a.ResAlert), Content: alertContent(a.ResAlert)})
	}
	for _, p := range r.ReservationPackages {
		q := p.ConsumptionDetails.DefaultQuantity.String()
		c.Packages = append(c.Packages, CloudPackage{InternalID: p.InternalID, Code: norm(p.PackageCode), Content: p.StartDate + "|" + p.EndDate + "|" + q})
	}
	for _, g := range r.PreferenceCollection {
		for _, p := range g.Preference {
			c.Preferences = append(c.Preferences, prefKey(g.PreferenceType, p.PreferenceValue))
		}
	}
	for _, m := range r.ReservationPaymentMethods {
		c.Payments[m.FolioView] = m.PaymentMethod
	}
	for _, it := range r.InventoryItems.Item {
		c.Items = append(c.Items, itemKey(it.Item.Code, it.Quantity, it.TimeSpan))
	}
	for _, g := range r.ReservationGuests {
		id := profileIDOf(g.ProfileInfo.ProfileIDList)
		if g.Primary == nil || *g.Primary {
			c.Guests = append([]string{id}, c.Guests...)
		} else {
			c.Guests = append(c.Guests, id)
		}
	}
	if len(r.RoomStay) > 0 {
		if err := json.Unmarshal(r.RoomStay, &c.RoomStay); err != nil {
			return CloudReservation{}, fmt.Errorf("getReservation room stay: %w", err)
		}
		var rs cloudRoomStay
		if err := json.Unmarshal(r.RoomStay, &rs); err != nil {
			return CloudReservation{}, fmt.Errorf("getReservation room stay: %w", err)
		}
		c.Arrival, c.Departure, c.Guarantee, c.Room = rs.ArrivalDate, rs.DepartureDate, rs.Guarantee.GuaranteeCode, rs.CurrentRoomInfo.RoomID
		for _, rr := range rs.RoomRates {
			amounts := map[string]float64{}
			for _, rt := range rr.Rates.Rate {
				for _, d := range days(rt.Start, rt.End) {
					amounts[d] = rt.Base.AmountBeforeTax
				}
			}
			block := ""
			if rr.ReservationBlock != nil {
				for _, id := range rr.ReservationBlock.BlockIDList {
					if strings.EqualFold(id.Type, "Block") {
						block = id.ID
					}
				}
			}
			for _, d := range days(rr.Start, rr.End) {
				c.Nights[d] = CloudNight{RatePlan: rr.RatePlanCode, RoomType: rr.RoomType, RoomTypeCharged: rr.RoomTypeCharged, Room: rr.RoomID, Amount: amounts[d],
					Adults: rr.GuestCounts.Adults, Children: rr.GuestCounts.Children, Market: rr.MarketCode, Source: rr.SourceCode}
				if block != "" {
					if c.Blocks == nil {
						c.Blocks = map[string]string{}
					}
					c.Blocks[d] = block
				}
			}
		}
	}
	return c, nil
}

// Updatable tells whether a cloud reservation takes an update: before arrival only
// (Reserved; UAT shows new reservations as Requested). In house, checked out, cancelled or
// no-show: nothing is sent.
func (c CloudReservation) Updatable() bool { return UpdatableStatus(c.Status) }

// UpdatableStatus: a reservation in this cloud status is before arrival and takes an update.
func UpdatableStatus(status string) bool {
	switch strings.ToLower(status) {
	case "reserved", "requested", "waitlisted":
		return true
	}
	return false
}

// putNote, putTrace, putAlert and putPackage are the sub-records of the update body; a
// changed one carries its cloud id.
type putNote struct {
	Comment ResComment `json:"comment"`
	ID      string     `json:"id,omitempty"`
	Type    string     `json:"type,omitempty"`
}

type putTrace struct {
	DepartmentID string        `json:"departmentId"`
	ID           string        `json:"id,omitempty"`
	ResolveInfo  *TraceResolve `json:"resolveInfo,omitempty"`
	TimeInfo     putTraceTime  `json:"timeInfo"`
	TraceText    string        `json:"traceText,omitempty"`
	Type         string        `json:"type,omitempty"`
}

// putTraceTime carries traceTime as Oracle's "add a new trace" sample and getReservation do:
// without it OPERA kept only the date of a changed trace (UAT 919310, 2026-11-02).
type putTraceTime struct {
	TraceOn   string `json:"traceOn"`
	TraceTime string `json:"traceTime,omitempty"`
}

type putAlert struct {
	Area                string `json:"area,omitempty"`
	Code                string `json:"code"`
	Description         string `json:"description,omitempty"`
	Global              bool   `json:"global"`
	ID                  string `json:"id,omitempty"`
	PrinterNotification bool   `json:"printerNotification"`
	ScreenNotification  bool   `json:"screenNotification"`
	Type                string `json:"type,omitempty"`
}

type putPackage struct {
	ConsumptionDetails PackageConsumption `json:"consumptionDetails"`
	EndDate            string             `json:"endDate"`
	InternalID         json.Number        `json:"internalId,omitempty"`
	PackageCode        string             `json:"packageCode"`
	StartDate          string             `json:"startDate"`
}

// roomStayCloudOnly are getReservation room stay fields that are computed or read-only and
// never sent back (with roomStayReadOnly of the block link).
var roomStayCloudOnly = map[string]bool{"currentRoomInfo": true}

// createOnly are create-body fields that are not sent in an update: the PMSID reference
// exists already, the status is OPERA's, the overrides are create-time instructions.
var createOnly = []string{"externalReferences", "reservationStatus", "computedReservationStatus", "overrideRoomOwnership", "overrideRotationRoom", "overrideInventoryCheck", "inventoryItems"}

// ReservationUpdate builds the putReservation body that brings cloud reservation resID to the
// V5 reservation b (its create body), and what the read-back checks.
func ReservationUpdate(b *ReservationBody, cloud CloudReservation, resID string) (PutReservationBody, ReservationUpdateExpect, []Problem) {
	var ps []Problem
	warn := func(field, code, text string) {
		ps = append(ps, Problem{Severity: SeverityWarning, Field: field, Code: code, Problem: text})
	}
	fail := func(field, code, text string) {
		ps = append(ps, Problem{Severity: SeverityError, Field: field, Code: code, Problem: text})
	}
	if b == nil || len(b.Reservations.Reservation) != 1 {
		fail("", "", "reservation update needs exactly one reservation in the body")
		return PutReservationBody{}, ReservationUpdateExpect{}, ps
	}
	item := b.Reservations.Reservation[0]
	raw, err := json.Marshal(item)
	if err != nil {
		fail("", "", err.Error())
		return PutReservationBody{}, ReservationUpdateExpect{}, ps
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		fail("", "", err.Error())
		return PutReservationBody{}, ReservationUpdateExpect{}, ps
	}
	for _, k := range createOnly {
		delete(out, k)
	}
	for _, k := range []string{"comments", "traces", "alerts", "reservationPackages", "preferenceCollection", "reservationPaymentMethods"} {
		delete(out, k)
	}
	out["reservationIdList"] = []any{map[string]any{"id": resID, "type": "Reservation"}}
	// Each guest as in the verified template (putReservation.jsonc, UAT 930796): its profile
	// ids with an empty profile.
	guests, _ := out["reservationGuests"].([]any)
	for _, g := range guests {
		if gm, ok := g.(map[string]any); ok {
			if pi, ok := gm["profileInfo"].(map[string]any); ok {
				if _, has := pi["profile"]; !has {
					pi["profile"] = map[string]any{}
				}
			}
		}
	}

	want := ReservationUpdateExpect{Records: map[string][]CloudRecord{}, Counts: map[string]int{}}
	if item.RoomStay != nil {
		out["roomStay"] = mergeRoomStay(out["roomStay"], cloud.RoomStay, cloud.Nights)
		want.Arrival, want.Departure = item.RoomStay.ArrivalDate, item.RoomStay.DepartureDate
		if item.RoomStay.Guarantee != nil {
			want.Guarantee = item.RoomStay.Guarantee.GuaranteeCode
		}
		want.Nights, want.NightRooms = v5Nights(item.RoomStay)
	}
	if len(item.ReservationGuests) > 0 {
		want.PrimaryGuest = profileIDOf(item.ReservationGuests[0].ProfileInfo.ProfileIDList)
	}

	// Notes, traces and alerts: matched on their key, exact content first.
	type sub struct {
		kind, field string
		keys        []string
		contents    []string
		send        func(i int, id, typ string) any
		describe    func(i int) string
	}
	subs := []sub{
		{kind: KindResNote, field: "Comments",
			send: func(i int, id, typ string) any {
				return putNote{Comment: item.Comments[i].Comment, ID: id, Type: idTypeIf(id, typ, "Comment")}
			},
			describe: func(i int) string { return item.Comments[i].Comment.CommentTitle }},
		{kind: KindResTrace, field: "ReservationTraces",
			send: func(i int, id, typ string) any {
				t := item.Traces[i]
				return putTrace{DepartmentID: t.DepartmentID, ID: id, ResolveInfo: t.ResolveInfo, TimeInfo: putTraceTime{TraceOn: t.TimeInfo.TraceOn, TraceTime: traceClock(t.TimeInfo.TraceOn)}, TraceText: t.TraceText, Type: idTypeIf(id, typ, "ResvTraceId")}
			},
			describe: func(i int) string { return item.Traces[i].DepartmentID + " " + item.Traces[i].TimeInfo.TraceOn }},
		{kind: KindResAlert, field: "Alerts",
			send: func(i int, id, typ string) any {
				a := item.Alerts[i]
				return putAlert{Area: a.Area, Code: a.Code, Description: a.Description, Global: a.Global, ID: id,
					PrinterNotification: a.PrinterNotification, ScreenNotification: a.ScreenNotification, Type: idTypeIf(id, typ, "Alert")}
			},
			describe: func(i int) string { return item.Alerts[i].Code }},
	}
	for _, c := range item.Comments {
		subs[0].keys, subs[0].contents = append(subs[0].keys, resNoteKey(c.Comment)), append(subs[0].contents, norm(c.Comment.Text.Value))
	}
	for _, t := range item.Traces {
		subs[1].keys, subs[1].contents = append(subs[1].keys, traceKey(t)), append(subs[1].contents, traceContent(t))
	}
	for _, a := range item.Alerts {
		subs[2].keys, subs[2].contents = append(subs[2].keys, alertKey(a)), append(subs[2].contents, alertContent(a))
	}
	bodyKey := map[string]string{KindResNote: "comments", KindResTrace: "traces", KindResAlert: "alerts"}
	for _, s := range subs {
		have := cloud.Records[s.kind]
		m, extra := pair(s.keys, s.contents, have)
		if s.kind == KindResTrace {
			m, extra = pairTraces(s.keys, s.contents, have)
		}
		var send []any
		added := 0
		for i := range s.keys {
			want.Records[s.kind] = append(want.Records[s.kind], CloudRecord{Key: s.keys[i], Content: s.contents[i]})
			switch j := m[i]; {
			case j < 0:
				send = append(send, s.send(i, "", ""))
				added++
			case have[j].Content != s.contents[i]:
				send = append(send, s.send(i, have[j].ID, have[j].Type))
			}
		}
		for _, j := range extra {
			warn(s.field, "", fmt.Sprintf("%s in OPERA Cloud (id %s) is not in the V5 export; left as it is", s.kind, have[j].ID))
		}
		want.Counts[s.kind] = len(have) + added
		if len(send) > 0 {
			out[bodyKey[s.kind]] = send
		}
	}

	// Packages: code first, then dates and quantity.
	var pkgKeys, pkgContents []string
	for _, p := range item.ReservationPackages {
		pkgKeys = append(pkgKeys, norm(p.PackageCode))
		pkgContents = append(pkgContents, fmt.Sprintf("%s|%s|%d", p.StartDate, p.EndDate, p.ConsumptionDetails.DefaultQuantity))
	}
	cloudPkgs := make([]CloudRecord, len(cloud.Packages))
	for i, p := range cloud.Packages {
		cloudPkgs[i] = CloudRecord{ID: p.InternalID.String(), Key: p.Code, Content: p.Content}
	}
	m, extra := pair(pkgKeys, pkgContents, cloudPkgs)
	var pkgs []any
	added := 0
	for i, p := range item.ReservationPackages {
		want.Packages = append(want.Packages, norm(p.PackageCode))
		pp := putPackage{ConsumptionDetails: p.ConsumptionDetails, EndDate: p.EndDate, PackageCode: p.PackageCode, StartDate: p.StartDate}
		switch j := m[i]; {
		case j < 0:
			pkgs = append(pkgs, pp)
			added++
		case cloudPkgs[j].Content != pkgContents[i]:
			if cloudPkgs[j].ID == "" {
				fail("Services", p.PackageCode, "package "+p.PackageCode+" changed ("+cloudPkgs[j].Content+" in OPERA Cloud, "+pkgContents[i]+" in V5) but OPERA Cloud gave no id for it; not updated")
				continue
			}
			pp.InternalID = json.Number(cloudPkgs[j].ID)
			pkgs = append(pkgs, pp)
		}
	}
	for _, j := range extra {
		warn("Services", cloud.Packages[j].Code, "package "+cloud.Packages[j].Code+" in OPERA Cloud is not in the V5 export; left as it is")
	}
	want.Counts["package"] = len(cloud.Packages) + added
	if len(pkgs) > 0 {
		out["reservationPackages"] = pkgs
	}

	// Preferences: only the new ones.
	var groups []ResPreferenceGroup
	for _, g := range item.PreferenceCollection {
		var add []ResPreference
		for _, p := range g.Preference {
			k := prefKey(g.PreferenceType, p.PreferenceValue)
			want.Preferences = append(want.Preferences, k)
			if !slices.Contains(cloud.Preferences, k) {
				add = append(add, p)
			}
		}
		if len(add) > 0 {
			groups = append(groups, ResPreferenceGroup{Preference: add, PreferenceType: g.PreferenceType})
		}
	}
	for _, k := range cloud.Preferences {
		if !slices.Contains(want.Preferences, k) {
			warn("Preferences", k, "preference "+k+" in OPERA Cloud is not in the V5 export; left as it is")
		}
	}
	if len(groups) > 0 {
		out["preferenceCollection"] = groups
	}

	// Payment methods: the whole V5 list when a window's method differs.
	changed := false
	v5Windows := map[int]bool{}
	for _, pm := range item.ReservationPaymentMethods {
		v5Windows[pm.FolioView] = true
		if !strings.EqualFold(cloud.Payments[pm.FolioView], pm.PaymentMethod) {
			changed = true
		}
	}
	for w, m := range cloud.Payments {
		if !v5Windows[w] {
			warn("ReservationPaymentMethods", m, fmt.Sprintf("payment method %s on folio window %d in OPERA Cloud is not in the V5 export; left as it is", m, w))
		}
	}
	if changed {
		out["reservationPaymentMethods"] = item.ReservationPaymentMethods
		want.Payments = map[int]string{}
		for _, pm := range item.ReservationPaymentMethods {
			want.Payments[pm.FolioView] = pm.PaymentMethod
		}
	}

	// Inventory items are not updated: a change is reported.
	var v5Items []string
	if item.InventoryItems != nil {
		for _, it := range item.InventoryItems.Item {
			span := DateRange{}
			if it.TimeSpan != nil {
				span = *it.TimeSpan
			}
			v5Items = append(v5Items, itemKey(it.Item.Code, it.Quantity, span))
		}
	}
	a, c := slices.Clone(v5Items), slices.Clone(cloud.Items)
	sort.Strings(a)
	sort.Strings(c)
	if !slices.Equal(a, c) {
		warn("RoomStay/InventoryItems", "", "inventory items differ (V5 "+strings.Join(a, ", ")+"; OPERA Cloud "+strings.Join(c, ", ")+"): not updated, change them in OPERA Cloud by hand")
	}

	return PutReservationBody{Reservations: []map[string]any{out}}, want, ps
}

// mergeRoomStay is the V5 room stay plus the top-level fields only the cloud has (sent back so
// putReservation does not clear them); a V5 night without a room keeps the cloud's.
func mergeRoomStay(v5 any, cloud map[string]any, nights map[string]CloudNight) any {
	stay, ok := v5.(map[string]any)
	if !ok {
		return v5
	}
	for k, v := range cloud {
		if _, has := stay[k]; has || roomStayReadOnly[k] || roomStayCloudOnly[k] || strings.HasSuffix(k, "Description") || k == "roomRates" {
			continue
		}
		stay[k] = v
	}
	rates, _ := stay["roomRates"].([]any)
	for _, r := range rates {
		rr, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if room, _ := rr["roomId"].(string); room != "" {
			continue
		}
		start, _ := rr["start"].(string)
		if n, ok := nights[start]; ok && n.Room != "" {
			rr["roomId"] = n.Room
		}
	}
	return stay
}

// NightAmounts gives the amount a create body sends for each night, by date (phase 18d: a
// share's legs are read back against it after the combine). Nil without a room stay.
func NightAmounts(b *ReservationBody) map[string]float64 {
	if b == nil || len(b.Reservations.Reservation) != 1 || b.Reservations.Reservation[0].RoomStay == nil {
		return nil
	}
	nights, _ := v5Nights(b.Reservations.Reservation[0].RoomStay)
	out := make(map[string]float64, len(nights))
	for d, n := range nights {
		out[d] = n.Amount
	}
	return out
}

// v5Nights expands the V5 room rates to one entry per night.
func v5Nights(rs *ResRoomStay) (map[string]CloudNight, bool) {
	out := map[string]CloudNight{}
	rooms := false
	for _, rr := range rs.RoomRates {
		amounts := map[string]float64{}
		for _, rt := range rr.Rates.Rate {
			for _, d := range days(rt.Start, rt.End) {
				amounts[d] = float64(rt.Base.AmountBeforeTax)
			}
		}
		if rr.RoomID != "" {
			rooms = true
		}
		for _, d := range days(rr.Start, rr.End) {
			out[d] = CloudNight{RatePlan: rr.RatePlanCode, RoomType: rr.RoomType, RoomTypeCharged: rr.RoomTypeCharged, Room: rr.RoomID, Amount: amounts[d],
				Adults: rr.GuestCounts.Adults, Children: rr.GuestCounts.Children, Market: rr.MarketCode, Source: rr.SourceCode}
		}
	}
	return out, rooms
}

// CheckReservationUpdate compares the read-back with what the update sent; nil = as expected.
func CheckReservationUpdate(want ReservationUpdateExpect, got CloudReservation) []string {
	var diff []string
	add := func(f string, a ...any) { diff = append(diff, fmt.Sprintf(f, a...)) }
	if want.Arrival != "" && (got.Arrival != want.Arrival || got.Departure != want.Departure) {
		add("stay %s..%s in the cloud, %s..%s sent", got.Arrival, got.Departure, want.Arrival, want.Departure)
	}
	if want.Guarantee != "" && !strings.EqualFold(got.Guarantee, want.Guarantee) {
		add("guarantee %s in the cloud, %s sent", got.Guarantee, want.Guarantee)
	}
	dates := make([]string, 0, len(want.Nights))
	for d := range want.Nights {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	for _, d := range dates {
		w, g := want.Nights[d], got.Nights[d]
		if !want.NightRooms {
			g.Room, w.Room = "", ""
		}
		if !strings.EqualFold(w.RatePlan, g.RatePlan) || !strings.EqualFold(w.RoomType, g.RoomType) || !strings.EqualFold(w.Room, g.Room) ||
			w.Adults != g.Adults || w.Children != g.Children || math.Abs(w.Amount-g.Amount) > 0.005 {
			add("night %s: %s/%s room %q %v, %d+%d in the cloud; %s/%s room %q %v, %d+%d sent", d,
				g.RatePlan, g.RoomType, g.Room, g.Amount, g.Adults, g.Children, w.RatePlan, w.RoomType, w.Room, w.Amount, w.Adults, w.Children)
		}
		// Compared only when sent: a body without it leaves OPERA Cloud's own choice.
		if w.RoomTypeCharged != "" && !strings.EqualFold(w.RoomTypeCharged, g.RoomTypeCharged) {
			add("night %s: room type to charge %s in the cloud, %s sent", d, g.RoomTypeCharged, w.RoomTypeCharged)
		}
		if w.Market != "" && !strings.EqualFold(w.Market, g.Market) {
			add("night %s: market %s in the cloud, %s sent", d, g.Market, w.Market)
		}
		if w.Source != "" && !strings.EqualFold(w.Source, g.Source) {
			add("night %s: source %s in the cloud, %s sent", d, g.Source, w.Source)
		}
	}
	for _, kind := range []string{KindResNote, KindResTrace, KindResAlert} {
		for _, r := range want.Records[kind] {
			if !hasRecord(got.Records[kind], r.Key, r.Content) {
				add("%s %q with the sent content is not in the cloud", kind, r.Key)
			}
		}
		if n := len(got.Records[kind]); n != want.Counts[kind] {
			add("%d %s records in the cloud, %d expected", n, kind, want.Counts[kind])
		}
	}
	for _, code := range want.Packages {
		if !slices.ContainsFunc(got.Packages, func(p CloudPackage) bool { return p.Code == code }) {
			add("package %s is not in the cloud", code)
		}
	}
	if n := len(got.Packages); n != want.Counts["package"] {
		add("%d packages in the cloud, %d expected", n, want.Counts["package"])
	}
	for _, k := range want.Preferences {
		if !slices.Contains(got.Preferences, k) {
			add("preference %s is not in the cloud", k)
		}
	}
	for w, m := range want.Payments {
		if !strings.EqualFold(got.Payments[w], m) {
			add("payment method %s on folio window %d in the cloud, %s sent", got.Payments[w], w, m)
		}
	}
	if want.PrimaryGuest != "" && (len(got.Guests) == 0 || got.Guests[0] != want.PrimaryGuest) {
		add("primary guest %v in the cloud, %s sent", got.Guests, want.PrimaryGuest)
	}
	return diff
}

func resNoteKey(c ResComment) string { return norm(c.Type) + "|" + norm(c.CommentTitle) }

// traceKey: department and day of the trace. The time is content: UAT 919310 (2026-11-02) kept
// only the date of a trace changed without traceTime, so a key with the minute would no longer
// find it and the next run would add the trace twice.
func traceKey(t ResTrace) string {
	day := t.TimeInfo.TraceOn
	if len(day) > 10 {
		day = day[:10]
	}
	return norm(t.DepartmentID) + "|" + day
}

// traceContent: "time|text|resolved"; the time is "HH:MM" or "" when OPERA holds only the date.
func traceContent(t ResTrace) string {
	resolved := "open"
	if t.ResolveInfo != nil && t.ResolveInfo.ResolvedOn != "" {
		resolved = "resolved"
	}
	return traceClock(t.TimeInfo.TraceOn) + "|" + norm(t.TraceText) + "|" + resolved
}

// traceClock is the "HH:MM" of "2025-12-30T10:00:00" or "2025-12-30 10:00:00.0" ("" for a date).
func traceClock(on string) string {
	if len(on) >= 16 {
		return on[11:16]
	}
	return ""
}

// pairTraces pairs V5 traces with cloud ones of the same department and day: the same content,
// then the same text, then the same time, then in order; extra are the cloud traces left.
func pairTraces(keys, contents []string, cloud []CloudRecord) ([]int, []int) {
	part := func(c string, i int) string {
		if f := strings.SplitN(c, "|", 3); len(f) == 3 {
			return f[i]
		}
		return c
	}
	tiers := []func(a, b string) bool{
		func(a, b string) bool { return a == b },
		func(a, b string) bool { return part(a, 1) == part(b, 1) },
		func(a, b string) bool { return part(a, 0) == part(b, 0) },
		func(a, b string) bool { return true },
	}
	m := make([]int, len(keys))
	for i := range m {
		m[i] = -1
	}
	taken := make([]bool, len(cloud))
	for _, same := range tiers {
		for i := range keys {
			if m[i] >= 0 {
				continue
			}
			for j, r := range cloud {
				if !taken[j] && r.Key == keys[i] && same(contents[i], r.Content) {
					m[i], taken[j] = j, true
					break
				}
			}
		}
	}
	var extra []int
	for j := range cloud {
		if !taken[j] {
			extra = append(extra, j)
		}
	}
	return m, extra
}

func alertKey(a ResAlert) string { return norm(a.Code) + "|" + norm(a.Area) }

func alertContent(a ResAlert) string {
	return fmt.Sprintf("%s|%v|%v", norm(a.Description), a.ScreenNotification, a.PrinterNotification)
}

func prefKey(typ, value string) string { return norm(typ) + "|" + norm(value) }

func itemKey(code string, qty int, span DateRange) string {
	return fmt.Sprintf("%s|%d|%s|%s", strings.ToUpper(code), qty, span.Start, span.End)
}

func profileIDOf(ids []IDRef) string {
	for _, id := range ids {
		if strings.EqualFold(id.Type, "Profile") {
			return id.ID
		}
	}
	return ""
}

// idTypeIf is the cloud's id type for a record sent with an id, else nothing.
func idTypeIf(id, answered, own string) string {
	if id == "" {
		return ""
	}
	return idType(answered, own)
}

// days lists the dates start..end, both included (OPERA's room rate and rate spans).
func days(start, end string) []string {
	s, err1 := time.Parse(time.DateOnly, start)
	e, err2 := time.Parse(time.DateOnly, end)
	if err1 != nil || err2 != nil {
		if start != "" {
			return []string{start}
		}
		return nil
	}
	var out []string
	for d := s; !d.After(e) && len(out) < 400; d = d.AddDate(0, 0, 1) {
		out = append(out, d.Format(time.DateOnly))
	}
	return out
}

// SetPutRoom sets the room of every night of an update body and returns the room it had (the
// first night's). Room "" leaves roomId out. A leg leaving a share is updated in steps (UAT
// 2026-11-02, RSV01491 on a NORATE leg): first its new rate in the shared room, then the break,
// then the rest without a room, and the V5 room is assigned last.
func SetPutRoom(put PutReservationBody, room string) string {
	return setPutRoom(put, room, true)
}

// KeepCloudStay gives every night of an update body the room type and block the cloud
// reservation has (phase 58c): the first step of a leg leaving a share sends its new rate only,
// because OPERA applies a block or room type sent to one sharing guest to the whole share (UAT
// HRSSG 2026-12-05: a block PUT on 1054731 moved its partner 1054729, a room type PUT on 1055109
// moved 1055107). A night the cloud does not have takes the cloud's first night. dropBlock
// leaves the block out (the share was taken out of its block first).
func KeepCloudStay(put PutReservationBody, cloud CloudReservation, dropBlock bool) {
	first := ""
	for d := range cloud.Nights {
		if first == "" || d < first {
			first = d
		}
	}
	if first == "" {
		return
	}
	for _, r := range put.Reservations {
		stay, _ := r["roomStay"].(map[string]any)
		rates, _ := stay["roomRates"].([]any)
		for _, x := range rates {
			rr, ok := x.(map[string]any)
			if !ok {
				continue
			}
			d, _ := rr["start"].(string)
			if _, ok := cloud.Nights[d]; !ok {
				d = first
			}
			n := cloud.Nights[d]
			if n.RoomType != "" {
				rr["roomType"] = n.RoomType
			}
			if n.RoomTypeCharged != "" {
				rr["roomTypeCharged"] = n.RoomTypeCharged
			} else {
				delete(rr, "roomTypeCharged")
			}
			if b := cloud.Blocks[d]; b != "" && !dropBlock {
				rr["reservationBlock"] = map[string]any{"blockIdList": []any{map[string]any{"id": b, "type": "Block"}}}
			} else {
				delete(rr, "reservationBlock")
			}
		}
	}
}

// PutRoom is the room of an update body (the first night's).
func PutRoom(put PutReservationBody) string {
	return setPutRoom(put, "", false)
}

func setPutRoom(put PutReservationBody, room string, set bool) string {
	old := ""
	for _, r := range put.Reservations {
		stay, _ := r["roomStay"].(map[string]any)
		rates, _ := stay["roomRates"].([]any)
		for _, x := range rates {
			rr, ok := x.(map[string]any)
			if !ok {
				continue
			}
			if id, _ := rr["roomId"].(string); old == "" {
				old = id
			}
			if !set {
				continue
			}
			if room == "" {
				delete(rr, "roomId")
			} else {
				rr["roomId"] = room
			}
		}
	}
	return old
}
