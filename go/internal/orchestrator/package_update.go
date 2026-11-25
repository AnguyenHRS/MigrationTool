package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Package update (phase 19e): a package in the cloud whose export changed is sent whole with
// putPackage (adjustOverlappingRange true, schedules as newTimeSpan + prices) and read back.

// packageVersion is the version body of this package (the create body: every V5 detail).
func (p *packagePoster) packageVersion() []byte {
	body, ps := transform.Package(p.src.pkg, p.opt.Package)
	if body == nil || transform.HasErrors(ps) {
		return nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil
	}
	return raw
}

// putBody builds the putPackage body.
func (p *packagePoster) putBody(report bool) (*transform.PutPackageBody, error) {
	body, ps := transform.Package(p.src.pkg, p.opt.Package)
	if report {
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
	}
	if body == nil || transform.HasErrors(ps) {
		return nil, invalidUpdateErr("the new version of the package is invalid; not updated")
	}
	put := transform.PackageUpdate(body)
	return &put, nil
}

func (p *packagePoster) readPackage(ctx context.Context, code string) (transform.CloudPackageCode, error) {
	raw, err := p.opt.Cloud.ReadPackage(ctx, code)
	if err != nil {
		return transform.CloudPackageCode{}, err
	}
	if raw == nil {
		return transform.CloudPackageCode{}, invalidUpdateErr("package " + code + " is not in OPERA Cloud any more")
	}
	return cloudPackageCode(raw)
}

// cloudPackageCode keeps what the package read-back compares from getPackage.
func cloudPackageCode(raw json.RawMessage) (transform.CloudPackageCode, error) {
	var p struct {
		Header struct {
			PrimaryDetails struct {
				Description string `json:"description"`
			} `json:"primaryDetails"`
			TransactionDetails struct {
				PackagePostingRules struct {
					TransactionCode struct {
						Code string `json:"code"`
					} `json:"transactionCode"`
				} `json:"packagePostingRules"`
			} `json:"transactionDetails"`
			PostingAttributes struct {
				PriceCalculationRule string `json:"priceCalculationRule"`
				PostingRhythm        struct {
					Type                string          `json:"type"`
					CustomStaySchedule  map[string]bool `json:"customStaySchedule"`
					CustomNightSchedule map[string]bool `json:"customNightSchedule"`
				} `json:"postingRhythm"`
			} `json:"postingAttributes"`
		} `json:"header"`
		Schedules []struct {
			Start          string `json:"start"`
			End            string `json:"end"`
			SchedulePrices []struct {
				Bucket    string   `json:"bucket"`
				UnitPrice *float64 `json:"unitPrice"`
			} `json:"schedulePrices"`
		} `json:"schedules"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return transform.CloudPackageCode{}, err
	}
	out := transform.CloudPackageCode{Description: p.Header.PrimaryDetails.Description,
		TransactionCode: p.Header.TransactionDetails.PackagePostingRules.TransactionCode.Code,
		CalculationRule: p.Header.PostingAttributes.PriceCalculationRule, Rhythm: p.Header.PostingAttributes.PostingRhythm.Type}
	// Only one custom schedule goes with a rhythm (phase 38e).
	if r := p.Header.PostingAttributes.PostingRhythm; r.CustomStaySchedule != nil {
		out.Nights = r.CustomStaySchedule
	} else {
		out.Nights = r.CustomNightSchedule
	}
	for _, s := range p.Schedules {
		c := transform.CloudPackageCodeSchedule{Start: s.Start, End: s.End, Buckets: map[string]*float64{}}
		// The base price is the entry without a bucket (or Bucket1); the others are the child
		// age groups (phase 38d). Without any of those, the first entry, as before.
		for _, sp := range s.SchedulePrices {
			switch sp.Bucket {
			case "", "Bucket1":
				if c.Price == nil {
					c.Price = sp.UnitPrice
				}
			default:
				c.Buckets[sp.Bucket] = sp.UnitPrice
			}
		}
		if c.Price == nil && len(s.SchedulePrices) > 0 && s.SchedulePrices[0].Bucket == "" {
			c.Price = s.SchedulePrices[0].UnitPrice
		}
		out.Schedules = append(out.Schedules, c)
	}
	return out, nil
}

func (p *packagePoster) packageUpdater() updateFunc {
	return func(ctx context.Context, code string, _ []byte) error {
		put, err := p.putBody(true)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(put)
		if err != nil {
			return err
		}
		if err := p.opt.Cloud.UpdatePackage(ctx, code, raw); err != nil {
			return err
		}
		got, err := p.readPackage(ctx, code)
		if err != nil {
			return err
		}
		if diff := transform.CheckPackageUpdate(*put, got); len(diff) > 0 {
			return readBackError("package " + code + " update accepted but the read-back differs: " + strings.Join(diff, "; "))
		}
		return nil
	}
}

// packageVerify checks a package version recorded as sent against the cloud.
func (p *packagePoster) packageVerify() func(context.Context, string) (string, error) {
	return func(ctx context.Context, code string) (string, error) {
		put, err := p.putBody(false)
		if err != nil {
			return "", nil // the update reports the invalid version
		}
		got, err := p.readPackage(ctx, code)
		if err != nil {
			return "", err
		}
		return strings.Join(transform.CheckPackageUpdate(*put, got), "; "), nil
	}
}

// packageOurs: the package was created by the tool, not matched to the hotel's own: only a
// create seeds a StepUpdate version (store.DoneSeed).
func packageOurs(ctx context.Context, st *store.Store, code string) bool {
	_, ok, err := st.Get(ctx, store.EntityPackage, code, store.StepUpdate)
	return err == nil && ok
}

// planPackageUpdate (phase 19e): a package in the cloud whose export and version changed plans
// its putPackage. With resend (phase 38b), a package the tool created plans its read-back and
// putPackage even when nothing changed; the live post sends the PUT only when the cloud lacks a
// V5 detail.
func planPackageUpdate(ctx context.Context, s packageSource, opt transform.PackageOptions, st *store.Store, update, resend bool) ([]Request, []transform.Problem) {
	created, ok, err := st.Get(ctx, store.EntityPackage, s.code, store.StepCreate)
	if err != nil || !ok {
		return nil, nil
	}
	changed := created.FileHash != (&fileHashes{}).of(s.file)
	if changed && !update {
		return nil, nil // set aside (UPDATE), as the live post does
	}
	if !changed {
		if !resend || !packageOurs(ctx, st, s.code) {
			return nil, nil
		}
		body, ps := transform.Package(s.pkg, opt)
		if body == nil || transform.HasErrors(ps) {
			return nil, ps
		}
		path := "/rtp/v1/hotels/" + opt.HotelID + "/packages/" + created.DstID
		return []Request{
			{Entity: store.EntityPackage, SrcID: s.code, File: s.file, Operation: "getPackage", Method: "GET", Path: path},
			{Entity: store.EntityPackage, SrcID: s.code, File: s.file, Operation: "putPackage", Method: "PUT", Path: path, Body: transform.PackageUpdate(body)},
		}, ps
	}
	body, ps := transform.Package(s.pkg, opt)
	if body == nil || transform.HasErrors(ps) {
		return nil, append(ps, transform.Problem{Severity: transform.SeverityWarning,
			Problem: "export changed since the package was posted (" + created.DstID + "); the new version is invalid, not updated"})
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, nil
	}
	if u, ok, err := st.Get(ctx, store.EntityPackage, s.code, store.StepUpdate); err == nil && ok && u.Status == store.Done && u.FileHash == bodyHash(raw) {
		return nil, nil
	}
	return []Request{{Entity: store.EntityPackage, SrcID: s.code, File: s.file, Operation: "putPackage", Method: "PUT",
		Path: "/rtp/v1/hotels/" + opt.HotelID + "/packages/" + created.DstID, Body: transform.PackageUpdate(body)}}, ps
}
