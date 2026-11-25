package transform

import (
	"math"
	"strconv"
	"strings"
)

// Package update (phase 19e, user decision 2026-11-03): the create body is sent with
// putPackage and adjustOverlappingRange true, each V5 detail as newTimeSpan + prices, as
// Oracle's sample "put Package": OPERA Cloud adjusts the overlapping ranges itself. A schedule
// OPERA added on its own (BENARAS: 2033-07-27 to 2035-11-20 at 0, UAT 15c) is not sent and
// stays.

// PutPackageBody is the putPackage body.
type PutPackageBody struct {
	PackageCode PutPackageInfo `json:"packageCode"`
}

// PutPackageInfo is the create's packageCodeType with adjustOverlappingRange; the embedded
// fields follow it, so the keys stay in sorted order.
type PutPackageInfo struct {
	AdjustOverlappingRange bool `json:"adjustOverlappingRange"`
	PackageInfo
}

// PackageUpdate builds the putPackage body from the create body.
func PackageUpdate(body *PackageBody) PutPackageBody {
	return PutPackageBody{PutPackageInfo{AdjustOverlappingRange: true, PackageInfo: body.PackageCode}}
}

// CloudPackageCode is the package as getPackage returns it: what the read-back compares.
type CloudPackageCode struct {
	Description     string
	TransactionCode string
	CalculationRule string
	Rhythm          string
	Schedules       []CloudPackageCodeSchedule
}

type CloudPackageCodeSchedule struct {
	Start, End string
	Price      *float64 // the base price (no bucket, or Bucket1)
	// Buckets are the child age group prices by bucket (Bucket2, Bucket3; phase 38d).
	Buckets map[string]*float64
}

// CheckPackageUpdate lists what the read-back lacks: the header fields sent and every V5
// schedule (same dates, same price).
func CheckPackageUpdate(want PutPackageBody, got CloudPackageCode) []string {
	var diff []string
	cmp := func(field, w, h string) {
		if w != "" && !strings.EqualFold(w, h) {
			diff = append(diff, field+" "+orNone(h)+", sent "+w)
		}
	}
	p := want.PackageCode
	cmp("description", p.Header.PrimaryDetails.Description, got.Description)
	if t := p.Header.TransactionDetails; t != nil && t.PackagePostingRules != nil && t.PackagePostingRules.TransactionCode != nil {
		cmp("transactionCode", t.PackagePostingRules.TransactionCode.Code, got.TransactionCode)
	}
	if a := p.Header.PostingAttributes; a != nil {
		cmp("priceCalculationRule", a.PriceCalculationRule, got.CalculationRule)
		if a.PostingRhythm != nil {
			cmp("postingRhythm", a.PostingRhythm.Type, got.Rhythm)
		}
	}
	for _, s := range p.Schedules {
		span := s.NewTimeSpan.StartDate + " to " + s.NewTimeSpan.EndDate
		var found *CloudPackageCodeSchedule
		for i := range got.Schedules {
			if c := got.Schedules[i]; c.Start == s.NewTimeSpan.StartDate && c.End == s.NewTimeSpan.EndDate {
				found = &got.Schedules[i]
				break
			}
		}
		if found == nil {
			diff = append(diff, "schedule "+span+" not found")
			continue
		}
		for _, p := range s.SchedulePrices {
			if p.UnitPrice == nil {
				continue
			}
			have, label := found.Price, "price"
			if p.Bucket != "" {
				have, label = found.Buckets[p.Bucket], p.Bucket+" price"
			}
			// OPERA keeps prices as float32: compare to the cent.
			if w := *p.UnitPrice; have == nil || math.Abs(*have-w) > 0.005 {
				got := "none"
				if have != nil {
					got = strconv.FormatFloat(*have, 'f', -1, 64)
				}
				diff = append(diff, "schedule "+span+" "+label+" "+got+", sent "+strconv.FormatFloat(w, 'f', -1, 64))
			}
		}
	}
	return diff
}
