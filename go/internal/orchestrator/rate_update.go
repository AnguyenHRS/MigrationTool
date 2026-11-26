package orchestrator

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Rate update (phase 19d): a rate plan in the cloud whose export changed gets the whole V5
// header (putRatePlan), its details paired with the cloud schedules (putRatePlanSchedules)
// and the details without a partner added (postRatePlanSchedules); then it is read back.

// rateVersion is the version body of this rate (nil: the new export does not transform).
func (p *ratePoster) rateVersion() []byte {
	v := transform.RateVersionOf(p.src.rate, p.ropt)
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}

// invalidUpdateErr: the new export cannot be sent as it is (a definite failure, like a
// read-back that differs: the job fails and the next post tries again).
func invalidUpdateErr(text string) error { return readBackError(text) }

// rateUpdater sends the update of one rate plan. Every attempt starts from a fresh read, so
// after a lost answer a schedule added by the earlier attempt is paired by its dates and
// changed, never added twice.
func (p *ratePoster) rateUpdater() updateFunc {
	return func(ctx context.Context, code string, _ []byte) error {
		plan, sched, ps := rateBodies(p.src.rate, p.ropt)
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		if plan == nil || transform.HasErrors(ps) {
			return invalidUpdateErr("the new version of the rate is invalid; not updated")
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			return err
		}
		if err := p.opt.Cloud.UpdateRatePlan(ctx, code, raw); err != nil {
			return err
		}
		read := func() (transform.CloudRatePlan, error) {
			got, err := p.opt.Cloud.ReadRatePlan(ctx, code)
			if err != nil {
				return transform.CloudRatePlan{}, err
			}
			if got == nil {
				return transform.CloudRatePlan{}, invalidUpdateErr("rate plan " + code + " is not in OPERA Cloud any more")
			}
			return cloudRatePlan(got), nil
		}
		cloud, err := read()
		if err != nil {
			return err
		}
		put, post, sps := transform.RateScheduleUpdate(sched, cloud.Schedules, p.ropt.BusinessDate)
		for _, pr := range sps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		if transform.HasErrors(sps) {
			return invalidUpdateErr("the schedules of rate plan " + code + " cannot be paired; not updated")
		}
		if put != nil {
			body, err := json.Marshal(put)
			if err != nil {
				return err
			}
			if err := p.opt.Cloud.UpdateRatePlanSchedules(ctx, code, body); err != nil {
				return schedulesErr("putRatePlanSchedules", err)
			}
		}
		if post != nil {
			body, err := json.Marshal(post)
			if err != nil {
				return err
			}
			if err := p.opt.Cloud.CreateRatePlanSchedules(ctx, code, body); err != nil {
				return schedulesErr("postRatePlanSchedules", err)
			}
		}
		after, err := read()
		if err != nil {
			return err
		}
		if diff := transform.CheckRateUpdate(plan, put, post, after); len(diff) > 0 {
			return readBackError("rate plan " + code + " update accepted but the read-back differs: " + strings.Join(diff, "; "))
		}
		return nil
	}
}

// schedulesErr names the call that failed; errors.As still finds the OHIP error inside, so a
// definite refusal stays definite.
func schedulesErr(op string, err error) error {
	if strings.HasPrefix(err.Error(), op+":") {
		return err // the OHIP error names its call already
	}
	return wrapped{text: op + ": " + err.Error(), err: err}
}

type wrapped struct {
	text string
	err  error
}

func (e wrapped) Error() string { return e.text }
func (e wrapped) Unwrap() error { return e.err }

// cloudRatePlan keeps what the rate update pairs and compares.
func cloudRatePlan(d *ohip.RatePlanDetails) transform.CloudRatePlan {
	out := transform.CloudRatePlan{BaseType: d.BaseType, StartSell: d.StartSell, EndSell: d.EndSell,
		CurrencyCode: d.CurrencyCode, ExchangePosting: d.ExchangePosting}
	for _, s := range d.Schedules {
		cs := transform.CloudSchedule{ID: s.ID, Start: s.Start, End: s.End,
			RoomTypes: s.RoomTypeList, Base: s.AdvancedDailyBaseRatePlanCode, Weekdays: s.Weekdays}
		var pk struct {
			Packages []struct {
				Code string `json:"code"`
			} `json:"packages"`
			PackageGroups []struct {
				Code string `json:"code"`
			} `json:"packageGroups"`
		}
		if len(s.RateSchedulePackages) > 0 && json.Unmarshal(s.RateSchedulePackages, &pk) == nil {
			for _, p := range pk.Packages {
				cs.Packages = append(cs.Packages, p.Code)
			}
			for _, g := range pk.PackageGroups {
				cs.Groups = append(cs.Groups, g.Code)
			}
		}
		var off struct {
			Offset           *float64 `json:"offset"`
			FlatOrPercentage string   `json:"flatOrPercentage"`
		}
		if len(s.AdvancedBaseRateOffset) > 0 && json.Unmarshal(s.AdvancedBaseRateOffset, &off) == nil {
			cs.Offset, cs.FlatOrPct = off.Offset, off.FlatOrPercentage
		}
		cs.Amounts = cloudAmounts(s.RateAmounts)
		out.Schedules = append(out.Schedules, cs)
	}
	return out
}

// cloudAmounts reads a cloud schedule's rateAmounts into transform.AmountsOf's keys (phase
// 40a). Numbers may come as JSON numbers or strings (Oracle's samples send strings); a value
// that is neither is left out, and nil means nothing could be read, so nothing is compared.
func cloudAmounts(raw json.RawMessage) map[string]float64 {
	if len(raw) == 0 {
		return nil
	}
	var prices map[string]json.RawMessage
	var in struct {
		Buckets []struct {
			MinimumAge json.RawMessage `json:"minimumAge"`
			MaximumAge json.RawMessage `json:"maximumAge"`
			RateAmount json.RawMessage `json:"rateAmount"`
		} `json:"rateByAgeBuckets"`
	}
	if json.Unmarshal(raw, &prices) != nil || json.Unmarshal(raw, &in) != nil {
		return nil
	}
	num := func(r json.RawMessage) (float64, bool) {
		f, err := strconv.ParseFloat(strings.Trim(string(r), `"`), 64)
		return f, err == nil
	}
	out := map[string]float64{}
	for _, n := range []string{"onePersonRate", "twoPersonRate", "threePersonRate", "fourPersonRate", "fivePersonRate",
		"extraPersonRate", "extraChildRate", "oneChildRate"} {
		if f, ok := num(prices[n]); ok {
			out[n] = f
		}
	}
	for _, bk := range in.Buckets {
		lo, ok1 := num(bk.MinimumAge)
		hi, ok2 := num(bk.MaximumAge)
		if f, ok := num(bk.RateAmount); ok && ok1 && ok2 {
			out["bucket "+strconv.Itoa(int(lo))+"-"+strconv.Itoa(int(hi))] = f
		}
	}
	return out
}

// rateVerify checks a rate version recorded as sent against OPERA Cloud: every V5 schedule
// must have a cloud partner holding what it sends (dates, weekdays, room types, base rate,
// offset, packages). The sell dates of the header are left out: they follow the business
// date, which moves every day. One read per run for a changed rate file only.
func (p *ratePoster) rateVerify() func(context.Context, string) (string, error) {
	return func(ctx context.Context, code string) (string, error) {
		_, sched, ps := rateBodies(p.src.rate, p.ropt)
		if transform.HasErrors(ps) {
			return "", nil // the update reports the invalid version
		}
		got, err := p.opt.Cloud.ReadRatePlan(ctx, code)
		if err != nil {
			return "", err
		}
		if got == nil {
			return "rate plan " + code + " not found", nil
		}
		cloud := cloudRatePlan(got)
		put, post, _ := transform.RateScheduleUpdate(sched, cloud.Schedules, p.ropt.BusinessDate)
		return strings.Join(transform.CheckRateUpdate(nil, put, post, cloud), "; "), nil
	}
}

// planRateUpdate (phase 19d): a rate plan in the cloud whose export and version changed plans
// its putRatePlan and putRatePlanSchedules. The schedule ids are read only at post time, so the
// schedules are shown unpaired and a warning says so.
func planRateUpdate(ctx context.Context, r rateSource, opt transform.RateOptions, st *store.Store) ([]Request, []transform.Problem) {
	created, ok, err := st.Get(ctx, store.EntityRate, r.code, store.StepCreate)
	if err != nil || !ok || created.FileHash == (&fileHashes{}).of(r.file) {
		return nil, nil
	}
	v := transform.RateVersionOf(r.rate, opt)
	plan, sched, ps := rateBodies(r.rate, opt)
	if v == nil || plan == nil || transform.HasErrors(ps) {
		return nil, append(ps, transform.Problem{Severity: transform.SeverityWarning,
			Problem: "export changed since the rate plan was posted (cloud ID " + created.DstID + "); the new version is invalid, not updated"})
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, nil
	}
	if u, ok, err := st.Get(ctx, store.EntityRate, r.code, store.StepUpdate); err == nil && ok && u.Status == store.Done && u.FileHash == bodyHash(raw) {
		return nil, nil // this version is in OPERA Cloud already
	}
	path := "/rtp/v1/hotels/" + opt.HotelID + "/ratePlans/" + created.DstID
	req := func(op, method, path string, body any) Request {
		return Request{Entity: store.EntityRate, SrcID: r.code, File: r.file, Operation: op, Method: method, Path: path, Body: body}
	}
	reqs := []Request{req("putRatePlan", "PUT", path, plan)}
	if sched != nil {
		// Shown in the shape sent: each detail with a placeholder for the cloud schedule id.
		put := transform.PutRateSchedulesBody{HotelID: sched.HotelID, RatePlanCode: sched.RatePlanCode}
		for i, s := range sched.RatePlanScheduleList {
			s.RateSchedulePackages = nil // never sent in an update (decisions: OPERA drops them)
			put.RatePlanScheduleList = append(put.RatePlanScheduleList, transform.RateScheduleChange{RatePlanScheduleDetail: s,
				RatePlanScheduleID: transform.RateScheduleID{ID: "{{ratePlanScheduleId:" + r.code + ":" + strconv.Itoa(i+1) + "}}", Type: "RateSetId"}})
		}
		reqs = append(reqs, req("putRatePlanSchedules", "PUT", path+"/schedules", put))
	}
	return reqs, append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: "export changed: rate plan " + created.DstID +
		" is updated; its schedule ids are read with getRatePlanSchedules at post time (same dates first, then by start order; a detail without a partner is added with postRatePlanSchedules)"})
}
