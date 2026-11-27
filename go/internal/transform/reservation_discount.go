package transform

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// discountRule is how a stay's V5 rate discounts are sent (phase 43b): send = the setting
// sendDiscounts; stayReason = RoomStay/mfdiscountReason, the reason of a rate period without
// its own.
type discountRule struct {
	send       bool
	stayReason string
}

func newDiscountRule(rs *oxi.RoomStay, opt ReservationOptions) discountRule {
	d := discountRule{send: opt.SendDiscounts}
	if rs != nil {
		d.stayReason = trim(rs.DiscountReason)
	}
	return d
}

func moneyPtr(m Money) *Money { return &m }

// zeroDiscount is the discount of a rate without one, or while sendDiscounts is off: amount 0,
// as before 43b.
func zeroDiscount() RateDiscount { return RateDiscount{Amount: moneyPtr(0)} }

// v5Discount reads a rate period's V5 discount quietly: its value (0 = none), type and reason
// (the rate period's, else the room stay's). ok is false when the value is not a number.
func v5Discount(r *oxi.Rate, stayReason string) (v float64, typ, reason, reasonField string, ok bool) {
	if r.Discount == nil || trim(r.Discount.ValueNum) == "" {
		return 0, "", "", "", true
	}
	v, err := strconv.ParseFloat(trim(r.Discount.ValueNum), 64)
	if err != nil {
		return 0, "", "", "", false
	}
	reason, reasonField = trim(r.Discount.Reason), "Rate/Discount/mfdiscountReason"
	if reason == "" {
		reason, reasonField = stayReason, "RoomStay/mfdiscountReason"
	}
	return v, strings.ToUpper(trim(r.Discount.Type)), reason, reasonField, true
}

// discount is one rate row's discount. PERCENT goes as percent (before 43b it went as an amount:
// 20 % sent as 20 off), AMOUNT as amount in the rate's currency; the reason goes through
// DiscountReasonCodesMapping (unmapped or not a cloud discount reason = error, never "").
// With sendDiscounts off every row gets a zero discount; discountWarning reports the V5 ones.
func (b *builder) discount(r *oxi.Rate, f string, d discountRule) RateDiscount {
	v, typ, reason, reasonField, ok := v5Discount(r, d.stayReason)
	if !ok {
		b.ps.add(SeverityError, f+"/Discount/valueNum", trim(r.Discount.ValueNum), "not an amount")
		return zeroDiscount()
	}
	if v == 0 || !d.send {
		return zeroDiscount()
	}
	var out RateDiscount
	switch typ {
	case "PERCENT":
		if v < 0 || v > 100 {
			b.ps.add(SeverityError, f+"/Discount/valueNum", trim(r.Discount.ValueNum), "discount percent outside 0-100")
			return zeroDiscount()
		}
		out.Percent = &v
	case "AMOUNT", "":
		out.Amount = moneyPtr(Money(v))
		if r.Amount != nil {
			out.CurrencyCode = trim(r.Amount.CurrencyCode)
		}
	default:
		b.ps.add(SeverityError, f+"/Discount/@type", typ, "unknown discount type (PERCENT or AMOUNT)")
		return zeroDiscount()
	}
	if reason == "" {
		b.ps.add(SeverityWarning, f+"/Discount/mfdiscountReason", "", "discount without a reason in V5: sent without discountReason")
		return out
	}
	out.DiscountReason = b.code(mapping.DiscountReasonFile, reasonField, reason, SeverityError)
	return out
}

// discountWarning: with sendDiscounts off, one warning per stay names the V5 discounts left
// out, so the hotel can check the amounts (V5 may hold them before or after the discount).
func (b *builder) discountWarning(rs *oxi.RoomStay, d discountRule) {
	if d.send {
		return
	}
	seen := map[string]bool{}
	for _, p := range rs.RatePlans {
		for i := range p.Rates {
			v, typ, reason, _, ok := v5Discount(&p.Rates[i], d.stayReason)
			if !ok || v == 0 {
				continue
			}
			s := strconv.FormatFloat(v, 'f', -1, 64)
			if typ == "PERCENT" {
				s += " %"
			} else if a := p.Rates[i].Amount; a != nil && trim(a.CurrencyCode) != "" {
				s += " " + trim(a.CurrencyCode)
			}
			if reason != "" {
				s += " (reason " + reason + ")"
			}
			seen[s] = true
		}
	}
	if len(seen) == 0 {
		return
	}
	list := make([]string, 0, len(seen))
	for s := range seen {
		list = append(list, s)
	}
	sort.Strings(list)
	b.ps.add(SeverityWarning, "RatePlan/Rates/Rate/Discount", strings.Join(list, ", "),
		fmt.Sprintf("V5 discount %s not sent (setting sendDiscounts off): the V5 amount is sent as it is", strings.Join(list, ", ")))
}

// discountKey is the segment key's discount part (phase 43b): the reason of a non-zero discount
// while discounts are sent, so a reason change splits the roomRates entry. "" otherwise.
func discountKey(r *oxi.Rate, d discountRule) string {
	if !d.send {
		return ""
	}
	v, _, reason, _, ok := v5Discount(r, d.stayReason)
	if !ok || v == 0 {
		return ""
	}
	return reason
}
