package transform

import (
	"fmt"

	"oxi2ohip/internal/oxi"
)

// FixedChargeRequest is one postFixedCharges body (csh, after the create; phase 17c). Oracle's
// Postman sample sends `fixedCharges` as one object, not the spec's array, so one request is
// made per V5 charge. No currency: OPERA Cloud uses the hotel's (as the sample).
type FixedChargeRequest struct {
	FixedCharges FixedCharge `json:"fixedCharges"`
}

type FixedCharge struct {
	Charge   FixedChargeDetail   `json:"charge"`
	Schedule FixedChargeSchedule `json:"schedule"`
}

type FixedChargeDetail struct {
	ChargeAmount FixedChargeAmount `json:"chargeAmount"`
	Quantity     int               `json:"quantity"`
	Supplement   string            `json:"supplement,omitempty"`
	Transaction  CodeOnly          `json:"transaction"`
}

type FixedChargeAmount struct {
	Amount Money `json:"amount"`
}

// CodeOnly is codeDescriptionType with the code only.
type CodeOnly struct {
	Code string `json:"code"`
}

// FixedChargeSchedule is fixedChargeScheduleType; start and end are inclusive dates.
type FixedChargeSchedule struct {
	End       string `json:"end"`
	Frequency string `json:"frequency"`
	Start     string `json:"start"`
}

// fixedChargeFrequencies are the V5 frequencies the tool sends: once and daily. Weekly and
// longer ones also need the day or date to execute, which no export has shown yet.
var fixedChargeFrequencies = map[string]bool{"O": true, "D": true}

// lastNight is the last revenue date of the stay: the day before departure, since OPERA Cloud
// refuses a fixed charge on the departure date (FOF01976). A day use (arrival = departure) has
// its one day only. "" when departure is not a date.
func lastNight(arrival, departure string) string {
	if departure == "" || arrival == departure {
		return departure
	}
	return dayBefore(departure)
}

// fixedCharges turns the V5 fixed charges into postFixedCharges bodies, kept inside the posted
// stay's nights (arrival, which for an in-house stay is the business date, to the night before
// departure).
func (b *builder) fixedCharges(in []oxi.FixedCharge, arrival, departure string) []FixedChargeRequest {
	var out []FixedChargeRequest
	for i, c := range in {
		f := fmt.Sprintf("RoomStay/ReservationFixedCharges/ReservationFixedCharge[%d]", i+1)
		code := b.code(mapTrxCode, f+"/transactionCode", c.TransactionCode, SeverityError)
		freq := trim(c.Frequency)
		if !fixedChargeFrequencies[freq] {
			b.ps.add(SeverityError, f+"/frequency", freq, "fixed charge frequency not supported (only O and D)")
			freq = ""
		}
		amount, okAmount := b.money(f+"/price", c.Price)
		start, end := b.date(f+"/beginDate", firstN(trim(c.BeginDate), 10)), b.date(f+"/endDate", firstN(trim(c.EndDate), 10))
		if start == "" || end == "" {
			b.ps.add(SeverityError, f, trim(c.TransactionCode), "fixed charge has no begin or end date")
		}
		if code == "" || freq == "" || !okAmount || start == "" || end == "" {
			continue
		}
		if arrival != "" && start < arrival {
			start = arrival
		}
		if last := lastNight(arrival, departure); last != "" && end > last {
			b.ps.add(SeverityWarning, f+"/endDate", end, "fixed charge ends on or after the departure "+departure+
				": ends on the last night "+last+" (OPERA Cloud posts no revenue on the departure date)")
			end = last
		}
		if start > end {
			b.ps.add(SeverityWarning, f, trim(c.TransactionCode), "fixed charge has no date in the stay "+arrival+".."+departure+": not migrated")
			continue
		}
		q := b.count(f+"/quantity", c.Quantity)
		if q == 0 {
			q = 1
		}
		out = append(out, FixedChargeRequest{FixedCharges: FixedCharge{
			Charge: FixedChargeDetail{
				ChargeAmount: FixedChargeAmount{Amount: amount}, Quantity: q,
				Supplement: trim(c.Supplement), Transaction: CodeOnly{Code: code},
			},
			Schedule: FixedChargeSchedule{Start: start, End: end, Frequency: freq},
		}})
	}
	return out
}
