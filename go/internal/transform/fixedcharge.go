package transform

import (
	"fmt"
	"time"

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

// FixedChargeSchedule is fixedChargeScheduleType; start and end are inclusive dates. OPERA
// Cloud requires end (OPERAWS-FOF00059): a V5 charge without one gets it from openEnd.
type FixedChargeSchedule struct {
	End       string `json:"end"`
	Frequency string `json:"frequency"`
	Start     string `json:"start"`
}

// fixedChargeFrequencies are the V5 frequencies the tool sends: once and daily. Weekly and
// longer ones (W, M, Q, Y in OHIP) also need the day or date to execute, which no export has
// shown yet.
var fixedChargeFrequencies = map[string]bool{"O": true, "D": true}

// openEnd is the end sent for a V5 charge without an end date (user, 2026-11-28), by
// frequency: once (O) ends on its begin date, the one day it posts; daily (D) runs to the
// stay's last night. Another frequency would also run to the last night, but is refused
// before (fixedChargeFrequencies). "" when the stay has no last night.
func openEnd(freq, start, last string) string {
	if freq == "O" {
		return start
	}
	return last
}

var openEndText = map[string]string{"O": "posted once, ends on its begin date", "D": "daily, ends on the last night"}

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
		start := b.date(f+"/beginDate", firstN(trim(c.BeginDate), 10))
		end := ""
		if v := firstN(trim(c.EndDate), 10); v != "" {
			if _, err := time.Parse(time.DateOnly, v); err != nil {
				b.ps.add(SeverityError, f+"/endDate", v, "fixed charge end date is not a date (YYYY-MM-DD)")
				continue
			}
			end = v
		}
		if start == "" {
			b.ps.add(SeverityError, f, trim(c.TransactionCode), "fixed charge has no begin date")
		}
		if code == "" || freq == "" || !okAmount || start == "" {
			continue
		}
		if arrival != "" && start < arrival {
			start = arrival
		}
		last := lastNight(arrival, departure)
		if end == "" {
			// OPERA Cloud requires an end (OPERAWS-FOF00059, UAT HRSSG 2026-11-28).
			if end = openEnd(freq, start, last); end == "" {
				b.ps.add(SeverityError, f+"/endDate", trim(c.TransactionCode), "fixed charge has no end date and the stay has no departure")
				continue
			}
			b.ps.add(SeverityWarning, f+"/endDate", end, "fixed charge has no end date: "+openEndText[freq]+" "+end)
		}
		if last != "" && end > last {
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
