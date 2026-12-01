package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// The fields of phase 24f: reservation fixed charge, linked reservation, profile relationship
// and profile negotiated rate. A line naming a second record (the reservation to link to, the
// other profile) waits until that record is in the job store too. Decisions (user, 2026-11-14):
// fixed charges in the migration's proven shape (17c: one object, the hotel's currency, O and D
// only); the link with the new operation postReservationLinks as Oracle's sample; a
// relationship's profile types read from OPERA Cloud.

// LinkedCloud is what the 24f fields need from OPERA Cloud (*ohip.Client).
type LinkedCloud interface {
	ReservationFixedCharges(ctx context.Context, reservationID string) ([]ohip.FixedChargeKey, error)
	CreateFixedCharge(ctx context.Context, reservationID string, body []byte) error
	ReservationCurrency(ctx context.Context, reservationID string) (string, error)
	ReservationLinks(ctx context.Context, reservationID string) ([]string, error)
	AddReservationLink(ctx context.Context, reservationID string, body []byte) error
	ProfileType(ctx context.Context, profileID string) (string, error)
	ProfileRelationships(ctx context.Context, profileID string) ([]ohip.RelationshipKey, error)
	AddProfileRelationship(ctx context.Context, sourceID, targetID string, body []byte) error
	ProfileNegotiatedRates(ctx context.Context, profileID string) ([]ohip.NegotiatedKey, error)
	CreateNegotiatedRates(ctx context.Context, body []byte) error
}

func linkedCloud(cloud any) (LinkedCloud, error) {
	c, ok := cloud.(LinkedCloud)
	if !ok {
		return nil, errors.New("the client cannot read or change these records")
	}
	return c, nil
}

// isoDate reads a YYYY-MM-DD date (a date-time keeps its date).
func isoDate(column, v string) (string, error) {
	if len(v) > 10 {
		v = v[:10]
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return "", fmt.Errorf("%s %q is not a date (YYYY-MM-DD)", column, v)
	}
	return v, nil
}

func amountText(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func jsonRequest(method, op, path string, b any) (Request, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return Request{}, err
	}
	return Request{Method: method, Operation: op, Path: path, Body: raw}, nil
}

// --- Reservation fixed charge ---

const mapTrxCode = "TransactionCodesMapping"

type fixedChargeData struct {
	Req      transform.FixedChargeRequest
	Currency string
}

func fixedChargeKey(code, start, end, freq string, amount float64) string {
	return strings.ToUpper(code) + "|" + start + "|" + end + "|" + strings.ToUpper(freq) + "|" + amountText(amount)
}

func fixedChargeLabel(code, start, end, freq string, amount float64) string {
	return fmt.Sprintf("%s %s %s..%s %s", code, strings.ToUpper(freq), start, end, amountText(amount))
}

// ReservationFixedCharge adds one fixed charge per CSV line with postFixedCharges in the
// migration's shape. A list: Done when a charge with the same code, dates, frequency and amount
// is there; Differs, never added, when the reservation holds a charge of that code with other
// dates, frequency or amount that no line of the file matches (it would bill twice, as the
// migration's own fixed-charge step refuses).
var ReservationFixedCharge = Field{
	Name: "reservation-fixed-charge", Title: "Reservation fixed charge", Group: "Reservation",
	Entity: store.EntityReservation, Operation: "postFixedCharges", Guard: true,
	Columns: []Column{
		resIDColumn,
		{Name: "TRX_CODE", Required: true, Mapping: mapTrxCode + ".json", Example: "2005", Help: "V5 transaction code, mapped to the OPERA Cloud transaction code"},
		{Name: "BEGIN_DATE", Required: true, Example: "2026-12-01", Help: "first day (YYYY-MM-DD)"},
		{Name: "END_DATE", Required: true, Example: "2026-12-03", Help: "last day (YYYY-MM-DD)"},
		{Name: "FREQUENCY", Required: true, Example: "D", Help: "O = once, D = daily (weekly and longer are not supported)"},
		{Name: "QUANTITY", Example: "1", Help: "how many; empty = 1"},
		{Name: "PRICE", Required: true, Example: "25.00", Help: "the amount per posting"},
		{Name: "CURRENCY", Example: "", Help: "empty, or the reservation's own currency (fixed charges post in it)"},
		{Name: "PERCENTAGE", Example: "", Help: "must be empty: a percentage charge is not supported"},
		{Name: "SUPPLEMENT", Example: "Late checkout fee", Help: "supplement text; may be empty"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		v5, freq := row.Get("TRX_CODE"), strings.ToUpper(row.Get("FREQUENCY"))
		switch {
		case v5 == "":
			return Item{}, "", errors.New("TRX_CODE is empty")
		case freq != "O" && freq != "D":
			return Item{}, freq, fmt.Errorf("FREQUENCY %q: O (once) or D (daily)", freq)
		case row.Get("PERCENTAGE") != "":
			return Item{}, row.Get("PERCENTAGE"), errors.New("PERCENTAGE must be empty: a percentage fixed charge is not supported")
		case utf8.RuneCountInString(row.Get("SUPPLEMENT")) > 2000:
			return Item{}, "", errors.New("SUPPLEMENT is longer than 2000 characters")
		}
		start, err := isoDate("BEGIN_DATE", row.Get("BEGIN_DATE"))
		if err != nil {
			return Item{}, "", err
		}
		end, err := isoDate("END_DATE", row.Get("END_DATE"))
		if err != nil {
			return Item{}, "", err
		}
		if end < start {
			return Item{}, "", errors.New("END_DATE is before BEGIN_DATE")
		}
		price, err := strconv.ParseFloat(row.Get("PRICE"), 64)
		if err != nil {
			return Item{}, row.Get("PRICE"), fmt.Errorf("PRICE %q is not an amount", row.Get("PRICE"))
		}
		qty := 1
		if q := row.Get("QUANTITY"); q != "" {
			if qty, err = strconv.Atoi(q); err != nil || qty < 1 {
				return Item{}, q, fmt.Errorf("QUANTITY %q: a whole number from 1", q)
			}
		}
		code, err := env.Resolver.Code(mapTrxCode, v5)
		if err != nil {
			return Item{}, v5, fmt.Errorf("TRX_CODE: %w", err)
		}
		req := transform.FixedChargeRequest{FixedCharges: transform.FixedCharge{
			Charge: transform.FixedChargeDetail{
				ChargeAmount: transform.FixedChargeAmount{Amount: transform.Money(price)}, Quantity: qty,
				Supplement: row.Get("SUPPLEMENT"), Transaction: transform.CodeOnly{Code: code},
			},
			Schedule: transform.FixedChargeSchedule{Start: start, End: end, Frequency: freq},
		}}
		return Item{Key: fixedChargeKey(code, start, end, freq, price), Label: fixedChargeLabel(code, start, end, freq, price), Group: strings.ToUpper(code),
			Data: fixedChargeData{Req: req, Currency: strings.ToUpper(row.Get("CURRENCY"))}}, "", nil
	},
	Resolve: func(ctx context.Context, env Env, id string, it Item) (Item, string, error) {
		d, ok := it.Data.(fixedChargeData)
		if !ok || d.Currency == "" {
			return it, "", nil
		}
		c, err := linkedCloud(env.Cloud)
		if err != nil {
			return it, "", err
		}
		cur, err := c.ReservationCurrency(ctx, id)
		if err != nil {
			return it, "", fmt.Errorf("read the reservation's currency: %w", err)
		}
		if !strings.EqualFold(cur, d.Currency) {
			return it, d.Currency, fmt.Errorf("CURRENCY %s: the reservation is in %s, and fixed charges post in it", d.Currency, cur)
		}
		return it, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, err := linkedCloud(cloud)
		if err != nil {
			return nil, err
		}
		ks, err := c.ReservationFixedCharges(ctx, id)
		var out []CloudItem
		for _, k := range ks {
			out = append(out, CloudItem{Key: fixedChargeKey(k.Code, k.Start, k.End, k.Frequency, k.Amount),
				Group: strings.ToUpper(k.Code), Value: fixedChargeLabel(k.Code, k.Start, k.End, k.Frequency, k.Amount)})
		}
		return out, err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(fixedChargeData)
		if !ok {
			return Request{}, errors.New("reservation-fixed-charge: no charge on this line")
		}
		return jsonRequest("POST", "postFixedCharges", "/csh/v1/hotels/"+env.HotelID+"/reservations/"+id+"/fixedCharges", d.Req)
	},
	Send: func(ctx context.Context, cloud any, id string, body []byte) error {
		c, err := linkedCloud(cloud)
		if err != nil {
			return err
		}
		return c.CreateFixedCharge(ctx, id, body)
	},
}

// --- Linked reservation ---

func linkKey(id string) string { return "link|" + id }

// LinkedReservation links the line's reservation to another migrated reservation with the new
// operation postReservationLinks (Oracle's sample). Done when the other one is among its links.
var LinkedReservation = Field{
	Name: "linked-reservation", Title: "Linked reservation", Group: "Reservation",
	Entity: store.EntityReservation, Operation: "postReservationLinks", Guard: true,
	Columns: []Column{
		resIDColumn,
		{Name: "LINK_TO_CONFIRMATION_NO", Required: true, Aliases: []string{"LINK_TO_V5_CONFIRMATION_NO"}, Example: "5288794",
			Help: "V5 confirmation number (the PMSID) of the reservation to link to; it waits until the migration has posted it"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		own, v5 := row.Get(resIDColumn.Name), row.Get("LINK_TO_CONFIRMATION_NO")
		switch {
		case v5 == "":
			return Item{}, "", errors.New("LINK_TO_CONFIRMATION_NO is empty")
		case v5 == own:
			return Item{}, v5, errors.New("a reservation cannot be linked to itself")
		}
		to, err := otherID(env, store.EntityReservation, v5, "LINK_TO_CONFIRMATION_NO")
		if err != nil {
			return Item{}, v5, err
		}
		return Item{Key: linkKey(to), Label: "linked to " + to + " (V5 " + v5 + ")", Data: to}, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, err := linkedCloud(cloud)
		if err != nil {
			return nil, err
		}
		ids, err := c.ReservationLinks(ctx, id)
		var out []CloudItem
		for _, l := range ids {
			if l != id {
				out = append(out, CloudItem{Key: linkKey(l)})
			}
		}
		return out, err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		to, ok := it.Data.(string)
		if !ok {
			return Request{}, errors.New("linked-reservation: no reservation to link to")
		}
		return jsonRequest("POST", "postReservationLinks", "/rsv/v1/hotels/"+env.HotelID+"/reservations/linkedReservations/"+to, transform.NewReservationLinkBody(id, to))
	},
	SendTo: func(ctx context.Context, cloud any, _ string, req Request) error {
		c, err := linkedCloud(cloud)
		if err != nil {
			return err
		}
		var b transform.ReservationLinkBody
		if err := json.Unmarshal(req.Body, &b); err != nil {
			return err
		}
		return c.AddReservationLink(ctx, b.LinkToReservationID.ID, req.Body) // the path's reservation
	},
}

// --- Profile relationship ---

type relData struct {
	Target, SourceCode, TargetCode string
	Primary                        bool
	Body                           transform.RelationshipBody
}

func relKey(target, sourceRelation string) string {
	return "rel|" + target + "|" + strings.ToUpper(sourceRelation)
}

// ProfileRelationship links the line's profile to another migrated profile with
// postProfileRelationship (the hotel's working request, 17t). The pair comes from OPERA Cloud's
// configuration for the two profiles' types, read from OPERA Cloud. Done when the profile holds a
// relationship with the other one in the same role.
var ProfileRelationship = Field{
	Name: "profile-relationship", Title: "Profile relationship", Group: "Profile",
	Entity: store.EntityProfile, Operation: "postProfileRelationship", Guard: true,
	Columns: []Column{
		nameIDColumn,
		{Name: "TARGET_V5_PROFILE_ID", Required: true, Example: "29470", Help: "V5 profile ID of the other profile; it waits until the migration has posted it"},
		{Name: "SOURCE_RELATION", Required: true, Mapping: mapping.RelationshipFile + ".json", Example: "CONTACT", Help: "this profile's role (V5 relation), as in OPERA Cloud's relationship configuration"},
		{Name: "TARGET_RELATION", Mapping: mapping.RelationshipFile + ".json", Example: "ACCOUNT", Help: "the other profile's role; empty = OPERA Cloud's pair of the source role"},
		{Name: "PRIMARY_YN", Example: "N", Help: "Y = primary relationship, N or empty = not"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		own, v5, src, tgt := row.Get("NAME_ID"), row.Get("TARGET_V5_PROFILE_ID"), row.Get("SOURCE_RELATION"), row.Get("TARGET_RELATION")
		switch {
		case v5 == "":
			return Item{}, "", errors.New("TARGET_V5_PROFILE_ID is empty")
		case v5 == own:
			return Item{}, v5, errors.New("a profile cannot have a relationship with itself")
		case src == "":
			return Item{}, "", errors.New("SOURCE_RELATION is empty")
		}
		primary, err := yesNo("PRIMARY_YN", row.Get("PRIMARY_YN"))
		if err != nil {
			return Item{}, row.Get("PRIMARY_YN"), err
		}
		srcCode, err := env.Resolver.Code(mapping.RelationshipFile, src)
		if err != nil {
			return Item{}, src, fmt.Errorf("SOURCE_RELATION: %w", err)
		}
		tgtCode := ""
		if tgt != "" {
			if tgtCode, err = env.Resolver.Code(mapping.RelationshipFile, tgt); err != nil {
				return Item{}, tgt, fmt.Errorf("TARGET_RELATION: %w", err)
			}
		}
		target, err := otherID(env, store.EntityProfile, v5, "TARGET_V5_PROFILE_ID")
		if err != nil {
			return Item{}, v5, err
		}
		return Item{Key: relKey(target, srcCode), Label: srcCode + " of " + target + " (V5 " + v5 + ")",
			Data: relData{Target: target, SourceCode: srcCode, TargetCode: tgtCode, Primary: primary}}, "", nil
	},
	Resolve: func(ctx context.Context, env Env, id string, it Item) (Item, string, error) {
		d, ok := it.Data.(relData)
		if !ok {
			return it, "", errors.New("profile-relationship: no relationship on this line")
		}
		c, err := linkedCloud(env.Cloud)
		if err != nil {
			return it, "", err
		}
		srcType, err := c.ProfileType(ctx, id)
		if err != nil {
			return it, "", fmt.Errorf("read the profile's type: %w", err)
		}
		tgtType, err := c.ProfileType(ctx, d.Target)
		if err != nil {
			return it, "", fmt.Errorf("read the other profile's type: %w", err)
		}
		body, err := transform.ResolveRelationship(env.Resolver, srcType, tgtType, d.SourceCode, d.TargetCode, d.Primary)
		if err != nil {
			return it, d.SourceCode, err
		}
		d.Body = body
		it.Data = d
		it.Label = fmt.Sprintf("%s/%s with %s %s", body.Relationship.SourceRelation, body.Relationship.TargetRelation, body.Relationship.TargetProfileType, d.Target)
		return it, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, err := linkedCloud(cloud)
		if err != nil {
			return nil, err
		}
		ks, err := c.ProfileRelationships(ctx, id)
		var out []CloudItem
		for _, k := range ks {
			out = append(out, CloudItem{Key: relKey(k.ProfileID, k.SourceRelation)})
		}
		return out, err
	},
	Body: func(_ Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(relData)
		if !ok || d.Body.Relationship.SourceRelation == "" {
			return Request{}, errors.New("profile-relationship: the relationship is not resolved")
		}
		return jsonRequest("POST", "postProfileRelationship", "/crm/v1/profiles/"+id+"/relationships/"+d.Target, d.Body)
	},
	SendTo: func(ctx context.Context, cloud any, id string, req Request) error {
		c, err := linkedCloud(cloud)
		if err != nil {
			return err
		}
		target := req.Path[strings.LastIndex(req.Path, "/")+1:]
		return c.AddProfileRelationship(ctx, id, target, req.Body)
	},
}

// --- Profile negotiated rate ---

const mapRatePlan = "RatePlanMapping"

type negData struct {
	Link  transform.NegotiatedLink
	Order *int
}

func negKey(rate, start, end string) string { return strings.ToUpper(rate) + "|" + start + "|" + end }

// ProfileNegotiatedRate links one rate plan to the line's profile with postNegotiatedRates
// (17g, Oracle's sample shape). Done when the profile holds that rate plan with the same dates.
var ProfileNegotiatedRate = Field{
	Name: "profile-negotiated-rate", Title: "Profile negotiated rate", Group: "Profile",
	Entity: store.EntityProfile, Operation: "postNegotiatedRates", Guard: true,
	Columns: []Column{
		nameIDColumn,
		{Name: "RATE_CODE", Required: true, Mapping: mapRatePlan + ".json", Example: "CORP1", Help: "V5 rate code, mapped to the OPERA Cloud rate plan"},
		{Name: "BEGIN_DATE", Required: true, Example: "2026-01-01", Help: "first day (YYYY-MM-DD)"},
		{Name: "END_DATE", Example: "2026-12-31", Help: "last day (YYYY-MM-DD); empty = open-ended"},
		{Name: "ORDER_BY", Example: "", Help: "order among the profile's negotiated rates; may be empty"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		v5 := row.Get("RATE_CODE")
		if v5 == "" {
			return Item{}, "", errors.New("RATE_CODE is empty")
		}
		start, err := isoDate("BEGIN_DATE", row.Get("BEGIN_DATE"))
		if err != nil {
			return Item{}, "", err
		}
		end := ""
		if e := row.Get("END_DATE"); e != "" {
			if end, err = isoDate("END_DATE", e); err != nil {
				return Item{}, "", err
			}
			if end < start {
				return Item{}, "", errors.New("END_DATE is before BEGIN_DATE")
			}
		}
		var order *int
		if o := row.Get("ORDER_BY"); o != "" {
			n, err := strconv.Atoi(o)
			if err != nil || n < 1 {
				return Item{}, o, fmt.Errorf("ORDER_BY %q: a whole number from 1", o)
			}
			order = &n
		}
		code, err := env.Resolver.Code(mapRatePlan, v5)
		if err != nil {
			return Item{}, v5, fmt.Errorf("RATE_CODE: %w", err)
		}
		label := code + " from " + start
		if end != "" {
			label += " to " + end
		}
		return Item{Key: negKey(code, start, end), Label: label,
			Data: negData{Link: transform.NegotiatedLink{RatePlan: code, Start: start, End: end}, Order: order}}, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, err := linkedCloud(cloud)
		if err != nil {
			return nil, err
		}
		ks, err := c.ProfileNegotiatedRates(ctx, id)
		var out []CloudItem
		for _, k := range ks {
			out = append(out, CloudItem{Key: negKey(k.RatePlan, firstTen(k.Start), firstTen(k.End))})
		}
		return out, err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(negData)
		if !ok {
			return Request{}, errors.New("profile-negotiated-rate: no rate on this line")
		}
		b := transform.NewNegotiatedRatesBody(id, []transform.NegotiatedLink{d.Link})
		b.NegotiatedRates[0].NegotiatedProfile[0].RateInfoList[0].NegotiatedRateOrder = d.Order
		return jsonRequest("POST", "postNegotiatedRates", "/rtp/v1/hotels/"+env.HotelID+"/negotiatedRates", b)
	},
	Send: func(ctx context.Context, cloud any, _ string, body []byte) error {
		c, err := linkedCloud(cloud)
		if err != nil {
			return err
		}
		return c.CreateNegotiatedRates(ctx, body)
	},
}

func firstTen(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}
