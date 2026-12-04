package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// The reservation fields of phase 24d: alert, external reference and UDF, each added with one
// putReservation in the collection's shape (transform.ResPartAddBody) and read with
// getReservation. Decisions (user, 2026-11-14): an alert with an empty AREA goes to Reservation;
// one external reference per type and one value per UDF, so another value in OPERA Cloud is
// Differs and never sent; character, numeric and date UDFs, UDFC14/UDFC15 refused (the tool's
// V5 ID stamps).

// ReservationCloud is what the reservation fields need from OPERA Cloud (*ohip.Client).
type ReservationCloud interface {
	ReservationForUpdate(ctx context.Context, reservationID string) (json.RawMessage, error)
	UpdateReservation(ctx context.Context, reservationID string, body []byte) error
}

// resIDColumn names the reservation by its V5 confirmation number, the PMSID the migration posted
// it with (decisions.md 2026-11-24, phase 37h). RESV_NAME_ID is not an alias: it is another
// series that overlaps the confirmations on other reservations, so it could name another guest's.
var resIDColumn = Column{Name: "CONFIRMATION_NO", Required: true, Aliases: []string{"V5_CONFIRMATION_NO"}, Example: "5288793",
	Help: "V5 confirmation number (CONFIRMATION_NO, the PMSID); the OPERA Cloud reservation is the one the migration posted it to. Not RESV_NAME_ID"}

func readResParts(ctx context.Context, cloud any, id string) (transform.CloudResParts, error) {
	c, ok := cloud.(ReservationCloud)
	if !ok {
		return transform.CloudResParts{}, errors.New("the client cannot read reservations")
	}
	raw, err := c.ReservationForUpdate(ctx, id)
	if err != nil {
		return transform.CloudResParts{}, err
	}
	return transform.ParseCloudResParts(raw)
}

func sendResPart(ctx context.Context, cloud any, id string, body []byte) error {
	c, ok := cloud.(ReservationCloud)
	if !ok {
		return errors.New("the client cannot change reservations")
	}
	return c.UpdateReservation(ctx, id, body)
}

func resPartRequest(env Env, id string, b transform.ResPartAddBody) (Request, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return Request{}, err
	}
	return Request{Method: "PUT", Operation: "putReservation", Path: "/rsv/v1/hotels/" + env.HotelID + "/reservations/" + id, Body: raw}, nil
}

// --- Reservation alert ---

const mapAlert = "AlertsMapping"

type alertData struct{ Code, Area, Description string }

// ReservationAlert adds one reservation alert per CSV line. Alerts are a list: Done only when an
// alert of the same code, area and description is there.
var ReservationAlert = Field{
	Name: "reservation-alert", Title: "Reservation alert", Group: "Reservation",
	Entity: store.EntityReservation, Operation: "putReservation",
	Columns: []Column{
		resIDColumn,
		{Name: "ALERT_CODE", Required: true, Mapping: mapAlert + ".json", Example: "VIP", Help: "V5 alert code, mapped to the OPERA Cloud alert code"},
		{Name: "AREA", Example: "CHECK-IN", Help: "where the alert shows: RESERVATION, CHECK-IN or CHECK-OUT; empty = RESERVATION"},
		{Name: "DESCRIPTION", Example: "Welcome amenity on arrival", Help: "the alert text"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		v5, v5Area, text := row.Get("ALERT_CODE"), row.Get("AREA"), row.Get("DESCRIPTION")
		if v5 == "" {
			return Item{}, "", errors.New("ALERT_CODE is empty")
		}
		area := "Reservation"
		if v5Area != "" {
			a, ok := transform.AlertArea(v5Area)
			if !ok {
				return Item{}, v5Area, fmt.Errorf("AREA %q: RESERVATION, CHECK-IN, CHECK-OUT or empty", v5Area)
			}
			area = a
		}
		code, err := env.Resolver.Code(mapAlert, v5)
		if err != nil {
			return Item{}, v5, fmt.Errorf("ALERT_CODE: %w", err)
		}
		return Item{Key: transform.ResAlertKey(code, area, text), Label: code + " @ " + area, Data: alertData{code, area, text}}, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		p, err := readResParts(ctx, cloud, id)
		return cloudItems(p.Alerts), err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(alertData)
		if !ok {
			return Request{}, errors.New("reservation-alert: no alert on this line")
		}
		return resPartRequest(env, id, transform.NewResAlertAddBody(env.HotelID, id, d.Code, d.Area, d.Description))
	},
	Send: sendResPart,
}

// --- Reservation external reference ---

type extRefData struct{ Type, Value string }

// ownRefTypes are the references the tool and OPERA keep: PMSID is the migration's duplicate
// check key (decisions.md 2026-10-10), OPERA the cloud's own id.
var ownRefTypes = map[string]bool{"PMSID": true, "OPERA": true}

// ReservationExternalReference adds one external reference per CSV line, one per type: the same
// type with another value in OPERA Cloud is Differs and never sent.
var ReservationExternalReference = Field{
	Name: "reservation-external-reference", Title: "Reservation external reference", Group: "Reservation",
	Entity: store.EntityReservation, Operation: "putReservation",
	Columns: []Column{
		resIDColumn,
		{Name: "EXT_REF_TYPE", Required: true, Example: "SYNXIS", Help: "the external system (reference type), sent as in V5; PMSID and OPERA are the tool's and OPERA's own"},
		{Name: "EXT_REF", Required: true, Example: "76706SF285189", Help: "the reference number in that system"},
	},
	Parse: func(_ Env, row csvin.Row) (Item, string, error) {
		typ, ref := strings.ToUpper(row.Get("EXT_REF_TYPE")), row.Get("EXT_REF")
		switch {
		case typ == "":
			return Item{}, "", errors.New("EXT_REF_TYPE is empty")
		case ref == "":
			return Item{}, "", errors.New("EXT_REF is empty")
		case ownRefTypes[typ]:
			return Item{}, typ, fmt.Errorf("EXT_REF_TYPE %s is kept by the tool and OPERA Cloud: never sent", typ)
		case utf8.RuneCountInString(typ) > 80 || utf8.RuneCountInString(ref) > 80:
			return Item{}, "", errors.New("EXT_REF_TYPE and EXT_REF hold at most 80 characters")
		}
		return Item{Key: transform.ResExtRefKey(typ, ref), Slot: strings.ToLower(typ), Value: ref, Label: typ, Data: extRefData{typ, ref}}, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		p, err := readResParts(ctx, cloud, id)
		var out []CloudItem
		for _, e := range p.ExtRefs {
			out = append(out, CloudItem{Key: transform.ResExtRefKey(e.Context, e.ID), Slot: strings.ToLower(strings.TrimSpace(e.Context)), Value: e.ID})
		}
		return out, err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(extRefData)
		if !ok {
			return Request{}, errors.New("reservation-external-reference: no reference on this line")
		}
		return resPartRequest(env, id, transform.NewResExtRefAddBody(env.HotelID, id, d.Type, d.Value))
	},
	Send: sendResPart,
}

// --- Reservation UDF ---

// udfName is a UDF name: kind C (character, 01-40), N (numeric, 01-40) or D (date, 01-20).
var udfName = regexp.MustCompile(`^UDF([CND])(\d{2})$`)

// stampUDFs hold the tool's V5 ID stamps (decisions.md 2026-10-26): never filled from a CSV.
var stampUDFs = map[string]bool{"UDFC14": true, "UDFC15": true}

type udfData struct{ Kind, Name, Value string }

// udfValue checks a CSV value for its kind and returns the form it is compared and sent in.
func udfValue(kind, v string) (string, error) {
	switch kind {
	case transform.UDFNumeric:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return "", fmt.Errorf("UDF_VALUE %q is not a number", v)
		}
		return strconv.FormatFloat(f, 'f', -1, 64), nil
	case transform.UDFDate:
		if _, err := time.Parse("2006-01-02", v); err != nil {
			return "", fmt.Errorf("UDF_VALUE %q is not a date (YYYY-MM-DD)", v)
		}
		return v, nil
	}
	if utf8.RuneCountInString(v) > 2000 {
		return "", errors.New("UDF_VALUE is longer than 2000 characters")
	}
	return v, nil
}

// cloudUDFValue is a cloud value in the same form (a number as written, a date maybe with time).
func cloudUDFValue(kind, v string) string {
	switch kind {
	case transform.UDFNumeric:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
	case transform.UDFDate:
		if len(v) > 10 {
			return v[:10]
		}
	}
	return v
}

func udfKey(name, value string) string { return name + "=" + value }

// ReservationUDF sets one reservation UDF per CSV line (character, numeric or date). A UDF holds
// one value: the same value in OPERA Cloud = Done, another value = Differs (never sent).
var ReservationUDF = Field{
	Name: "reservation-udf", Title: "Reservation UDF", Group: "Reservation",
	Entity: store.EntityReservation, Operation: "putReservation",
	Columns: []Column{
		resIDColumn,
		{Name: "UDF_NAME", Required: true, Example: "UDFC23", Help: "UDFC01-40 (text), UDFN01-40 (number) or UDFD01-20 (date); UDFC14 and UDFC15 hold the tool's V5 ID stamps"},
		{Name: "UDF_VALUE", Required: true, Example: "5040121077", Help: "the value: text, a number, or a date YYYY-MM-DD"},
	},
	Parse: func(_ Env, row csvin.Row) (Item, string, error) {
		name, v := strings.ToUpper(row.Get("UDF_NAME")), row.Get("UDF_VALUE")
		m := udfName.FindStringSubmatch(name)
		if m == nil {
			return Item{}, name, fmt.Errorf("UDF_NAME %q: UDFC01-40, UDFN01-40 or UDFD01-20", name)
		}
		n, _ := strconv.Atoi(m[2])
		if limit := map[string]int{"C": 40, "N": 40, "D": 20}[m[1]]; n < 1 || n > limit {
			return Item{}, name, fmt.Errorf("UDF_NAME %q: UDF%s01-%d", name, m[1], limit)
		}
		if stampUDFs[name] {
			return Item{}, name, fmt.Errorf("%s holds the tool's V5 ID stamp: never filled from a CSV", name)
		}
		if v == "" {
			return Item{}, "", errors.New("UDF_VALUE is empty")
		}
		value, err := udfValue(m[1], v)
		if err != nil {
			return Item{}, "", err
		}
		return Item{Key: udfKey(name, value), Slot: name, Value: value, Label: name, Data: udfData{m[1], name, value}}, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		p, err := readResParts(ctx, cloud, id)
		var out []CloudItem
		for _, u := range p.UDFs {
			kind := ""
			if m := udfName.FindStringSubmatch(u.Name); m != nil {
				kind = m[1]
			}
			v := cloudUDFValue(kind, u.Value)
			out = append(out, CloudItem{Key: udfKey(u.Name, v), Slot: u.Name, Value: v})
		}
		return out, err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(udfData)
		if !ok {
			return Request{}, errors.New("reservation-udf: no UDF on this line")
		}
		return resPartRequest(env, id, transform.NewResUDFAddBody(env.HotelID, id, d.Kind, d.Name, d.Value))
	},
	Send: sendResPart,
}

// --- Reservation TA record locator ---

// taLocatorMax is the spec's limit of a reservationIdList id (rsv.json uniqueID_Type).
const taLocatorMax = 80

// ReservationTARecordLocator sets the TA record locator of a reservation already in OPERA Cloud
// (phase 57b, decisions.md 2026-12-04) with the user's minimal putReservation. It is a PUT, but
// the record is read first (Guard): the same locator there = Done, another one = Differs, never
// overwritten.
var ReservationTARecordLocator = Field{
	Name: "reservation-ta-record-locator", Title: "TA record locator", Group: "Reservation",
	Entity: store.EntityReservation, Operation: "putReservation", Guard: true,
	Columns: []Column{
		resIDColumn,
		{Name: "TA_RECORD_LOCATOR", Required: true, Example: "YAC/24907493", Help: "the travel agent's record locator (V5 ReservationReference TA_RECORD_LOCATOR); a different one already in OPERA Cloud is reported, never overwritten"},
	},
	Parse: func(_ Env, row csvin.Row) (Item, string, error) {
		v := strings.TrimSpace(row.Get("TA_RECORD_LOCATOR"))
		switch {
		case v == "":
			return Item{}, "", errors.New("TA_RECORD_LOCATOR is empty")
		case utf8.RuneCountInString(v) > taLocatorMax:
			return Item{}, "", fmt.Errorf("TA_RECORD_LOCATOR holds at most %d characters", taLocatorMax)
		}
		return Item{Key: taLocatorKey(v), Slot: "ta-record-locator", Value: v, Label: "TA record locator", Data: v}, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		p, err := readResParts(ctx, cloud, id)
		var out []CloudItem
		for _, v := range p.TALocators {
			out = append(out, CloudItem{Key: taLocatorKey(v), Slot: "ta-record-locator", Value: v})
		}
		return out, err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		v, ok := it.Data.(string)
		if !ok || v == "" {
			return Request{}, errors.New("reservation-ta-record-locator: no locator on this line")
		}
		return resPartRequest(env, id, transform.NewResTALocatorAddBody(env.HotelID, id, v))
	},
	Send: sendResPart,
}

// taLocatorKey compares locators as in the export, case included (user, 2026-12-04): a locator
// that differs only in case is Differs, reported and never sent.
func taLocatorKey(v string) string { return "ta:" + strings.TrimSpace(v) }
