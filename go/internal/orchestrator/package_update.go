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

// packageVersion is the version body of this package: built without the business date.
func (p *packagePoster) packageVersion() []byte {
	opt := p.opt.Package
	opt.BusinessDate = ""
	body, ps := transform.Package(p.src.pkg, opt)
	if body == nil || transform.HasErrors(ps) {
		return nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil
	}
	return raw
}

// putBody builds the putPackage body (with the business date).
func (p *packagePoster) putBody(report bool) (*transform.PutPackageBody, error) {
	body, ps := transform.Package(p.src.pkg, p.opt.Package)
	if report {
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
	}
	if body == nil || transform.HasErrors(ps) {
		return nil, invalidUpdateErr("the new version of the package is invalid or every detail ended before the business date; not updated")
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
					Type string `json:"type"`
				} `json:"postingRhythm"`
			} `json:"postingAttributes"`
		} `json:"header"`
		Schedules []struct {
			Start          string `json:"start"`
			End            string `json:"end"`
			SchedulePrices []struct {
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
	for _, s := range p.Schedules {
		c := transform.CloudPackageCodeSchedule{Start: s.Start, End: s.End}
		if len(s.SchedulePrices) > 0 {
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

// planPackageUpdate (phase 19e): a package in the cloud whose export and version changed plans
// its putPackage.
func planPackageUpdate(ctx context.Context, s packageSource, opt transform.PackageOptions, st *store.Store, ag again) ([]Request, []transform.Problem) {
	created, ok, err := st.Get(ctx, store.EntityPackage, s.code, store.StepCreate)
	if err != nil || !ok {
		return nil, nil
	}
	unchanged := created.FileHash == (&fileHashes{}).of(s.file)
	if ag.skip(unchanged, false) {
		return nil, nil
	}
	vopt := opt
	vopt.BusinessDate = ""
	v, _ := transform.Package(s.pkg, vopt)
	body, ps := transform.Package(s.pkg, opt)
	if v == nil || body == nil || transform.HasErrors(ps) {
		if unchanged {
			return nil, nil // a re-send of a version invalid or ended now: not sent again (phase 47)
		}
		return nil, append(ps, transform.Problem{Severity: transform.SeverityWarning,
			Problem: "export changed since the package was posted (" + created.DstID + "); the new version is invalid or ended, not updated"})
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, nil
	}
	sent := versionSent(ctx, st, store.EntityPackage, s.code, bodyHash(raw))
	if ag.skip(unchanged, sent) {
		return nil, nil
	}
	if resent := ag.note(unchanged, sent, "package "+created.DstID); resent != "" {
		ps = append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: resent})
	}
	return []Request{{Entity: store.EntityPackage, SrcID: s.code, File: s.file, Operation: "putPackage", Method: "PUT",
		Path: "/rtp/v1/hotels/" + opt.HotelID + "/packages/" + created.DstID, Body: transform.PackageUpdate(body)}}, ps
}
