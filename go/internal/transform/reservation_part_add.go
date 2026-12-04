package transform

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Adding one alert, one external reference or one UDF to a reservation already in OPERA Cloud
// (phase 24d, Update missing data), with putReservation. Each body is the collection's request
// (Newsamples/PatchingOHIP, recorded in docs/ohip-templates/putReservation.jsonc): the part and
// the reservation's id, nothing else, so the PUT leaves every other part as it is. Left out of
// the collection's alert request (user, 2026-11-14): customReference "" (never an empty string)
// and preRegistered / allowMobileCheckout false (reservation-level settings).

// ResPartAddBody is the putReservation body that adds one part. Fields in sorted key order.
type ResPartAddBody struct {
	Reservations []ResPartAddReservation `json:"reservations"`
}

type ResPartAddReservation struct {
	Alerts             []ResAlertAdd  `json:"alerts,omitempty"`
	ExternalReferences []ResExtRefAdd `json:"externalReferences,omitempty"`
	HotelID            string         `json:"hotelId"`
	ReservationIDList  []TypedID      `json:"reservationIdList"`
	UserDefinedFields  *ResUDFsAdd    `json:"userDefinedFields,omitempty"`
}

// ResAlertAdd is an alert as the collection sends it.
type ResAlertAdd struct {
	Area                string `json:"area"`
	Code                string `json:"code"`
	Description         string `json:"description,omitempty"`
	PrinterNotification bool   `json:"printerNotification"`
	ScreenNotification  bool   `json:"screenNotification"`
}

type ResExtRefAdd struct {
	ID        string `json:"id"`
	IDContext string `json:"idContext"`
}

// ResUDFsAdd holds one UDF in the list of its kind (spec rsv.json userDefinedFieldsType).
type ResUDFsAdd struct {
	CharacterUDFs []UDF        `json:"characterUDFs,omitempty"`
	DateUDFs      []UDF        `json:"dateUDFs,omitempty"`
	NumericUDFs   []NumericUDF `json:"numericUDFs,omitempty"`
}

// NumericUDF is a numeric UDF: the value is a JSON number (spec numericUDFType).
type NumericUDF struct {
	Name  string      `json:"name"`
	Value json.Number `json:"value"`
}

// UDF kinds by name prefix.
const (
	UDFCharacter = "C"
	UDFNumeric   = "N"
	UDFDate      = "D"
)

func resPart(hotelID, reservationID string) ResPartAddReservation {
	return ResPartAddReservation{HotelID: hotelID, ReservationIDList: []TypedID{{ID: reservationID, Type: "Reservation"}}}
}

// NewResAlertAddBody adds one alert: code and area resolved (never ""), on screen, not printed.
func NewResAlertAddBody(hotelID, reservationID, code, area, description string) ResPartAddBody {
	r := resPart(hotelID, reservationID)
	r.Alerts = []ResAlertAdd{{Area: area, Code: code, Description: description, ScreenNotification: true}}
	return ResPartAddBody{Reservations: []ResPartAddReservation{r}}
}

// NewResExtRefAddBody adds one external reference.
func NewResExtRefAddBody(hotelID, reservationID, context, id string) ResPartAddBody {
	r := resPart(hotelID, reservationID)
	r.ExternalReferences = []ResExtRefAdd{{ID: id, IDContext: context}}
	return ResPartAddBody{Reservations: []ResPartAddReservation{r}}
}

// NewResUDFAddBody sets one UDF; kind is UDFCharacter, UDFNumeric (value a valid number) or
// UDFDate (value YYYY-MM-DD).
func NewResUDFAddBody(hotelID, reservationID, kind, name, value string) ResPartAddBody {
	r := resPart(hotelID, reservationID)
	u := &ResUDFsAdd{}
	switch kind {
	case UDFNumeric:
		u.NumericUDFs = []NumericUDF{{Name: name, Value: json.Number(value)}}
	case UDFDate:
		u.DateUDFs = []UDF{{Name: name, Value: value}}
	default:
		u.CharacterUDFs = []UDF{{Name: name, Value: value}}
	}
	r.UserDefinedFields = u
	return ResPartAddBody{Reservations: []ResPartAddReservation{r}}
}

// NewResTALocatorAddBody sets the reservation's TA record locator (phase 57b): the user's body
// (UAT HRSSG 1039180, 916349, 934856, 2026-12-04), only hotelId and reservationIdList with the
// reservation's own ID first and the locator as TaRecordLocator; nothing else changed in OPERA.
func NewResTALocatorAddBody(hotelID, reservationID, locator string) ResPartAddBody {
	r := resPart(hotelID, reservationID)
	r.ReservationIDList = append(r.ReservationIDList, TypedID{ID: locator, Type: TALocatorType})
	return ResPartAddBody{Reservations: []ResPartAddReservation{r}}
}

// TALocatorType is the reservationIdList type of the TA record locator (phase 57a).
const TALocatorType = "TaRecordLocator"

// ResAlertKey is the content key of an alert: code, area and description, case and spaces aside.
func ResAlertKey(code, area, description string) string {
	return norm(code) + "|" + norm(area) + "|" + norm(description)
}

// ResExtRefKey is the content key of an external reference: type and value.
func ResExtRefKey(context, id string) string { return norm(context) + "|" + strings.TrimSpace(id) }

// CloudUDF is one UDF a cloud reservation holds; Value is its text (a number or date as sent).
type CloudUDF struct{ Name, Value string }

// CloudResParts are the alerts, external references and UDFs of a cloud reservation.
type CloudResParts struct {
	Alerts  []CloudComment // ID + ResAlertKey
	ExtRefs []CloudExtRef
	UDFs    []CloudUDF
	// TALocators are the reservationIdList IDs of type TaRecordLocator (phase 57b).
	TALocators []string
}

// CloudExtRef is one external reference of a cloud reservation.
type CloudExtRef struct{ Context, ID string }

// ParseCloudResParts reads the alerts, external references, UDFs and TA record locators of a getReservation
// reservation (ohip.ReservationForUpdate).
func ParseCloudResParts(raw json.RawMessage) (CloudResParts, error) {
	var r struct {
		Alerts []struct {
			Area        string `json:"area"`
			Code        string `json:"code"`
			Description string `json:"description"`
			ID          string `json:"id"`
		} `json:"alerts"`
		ReservationIDList []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"reservationIdList"`
		ExternalReferences []struct {
			ID        string `json:"id"`
			IDContext string `json:"idContext"`
		} `json:"externalReferences"`
		UserDefinedFields struct {
			CharacterUDFs []udfJSON `json:"characterUDFs"`
			NumericUDFs   []udfJSON `json:"numericUDFs"`
			DateUDFs      []udfJSON `json:"dateUDFs"`
		} `json:"userDefinedFields"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return CloudResParts{}, fmt.Errorf("getReservation answer: %w", err)
	}
	var out CloudResParts
	for _, a := range r.Alerts {
		out.Alerts = append(out.Alerts, CloudComment{ID: a.ID, Key: ResAlertKey(a.Code, a.Area, a.Description)})
	}
	for _, e := range r.ExternalReferences {
		out.ExtRefs = append(out.ExtRefs, CloudExtRef{Context: e.IDContext, ID: e.ID})
	}
	for _, id := range r.ReservationIDList {
		if strings.EqualFold(strings.TrimSpace(id.Type), TALocatorType) && strings.TrimSpace(id.ID) != "" {
			out.TALocators = append(out.TALocators, strings.TrimSpace(id.ID))
		}
	}
	for _, list := range [][]udfJSON{r.UserDefinedFields.CharacterUDFs, r.UserDefinedFields.NumericUDFs, r.UserDefinedFields.DateUDFs} {
		for _, u := range list {
			out.UDFs = append(out.UDFs, CloudUDF{Name: strings.ToUpper(u.Name), Value: u.text()})
		}
	}
	return out, nil
}

// udfJSON reads a UDF value whatever its JSON type (text, number or date string).
type udfJSON struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}

func (u udfJSON) text() string {
	var s string
	if json.Unmarshal(u.Value, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(u.Value)) // a number as written
}

// AlertArea turns a V5 alert area name into OPERA's area (Reservation, CheckIn, CheckOut), as
// the migration does; ok is false for a name it does not know.
func AlertArea(v5 string) (area string, ok bool) {
	area, ok = alertAreas[strings.ToUpper(strings.TrimSpace(v5))]
	return area, ok
}
