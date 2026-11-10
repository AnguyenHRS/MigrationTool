package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Stays (phase 12, decisions.md 2026-10-24): each V5 stay file becomes a stay record of its
// guest profile (postStayRecord). A stay waits until every profile it names has a cloud ID.
// Before a post the profile's stay records are read (getProfileStatistics), so a lost answer
// or a re-run never posts a stay twice.

type staySource struct {
	id   string // transform.StayID
	file string
	stay *oxi.Stay
}

// stayOptions are the transformer options of a stay: the reservation's resolver and hotel.
func stayOptions(ropt transform.ReservationOptions, profileID func(string) string) transform.StayOptions {
	return transform.StayOptions{Resolver: ropt.Resolver, HotelID: ropt.HotelID, ProfileID: profileID}
}

// missingStayProfiles lists the V5 profiles a stay names that have no cloud ID and are not
// created in this run (available; nil in the live post, which runs after the profiles).
func missingStayProfiles(ctx context.Context, x *oxi.Stay, available map[string]bool, st *store.Store) []string {
	var missing []string
	for _, v := range transform.StayProfileIDs(x) {
		if available[v] {
			continue
		}
		if done, _ := isDone(ctx, st, store.EntityProfile, v); !done {
			missing = append(missing, v)
		}
	}
	return missing
}

// postStays posts the run's stays through the pool, after every profile.
func postStays(ctx context.Context, stays []staySource, hashes *fileHashes, opt PostOptions) (ResCounts, []jobResult) {
	var counts ResCounts
	results := make([]jobResult, len(stays))
	runPool(ctx, opt.Workers, len(stays), func(ctx context.Context, i int) {
		if opt.closed(stays[i].file) {
			results[i] = notSentResult()
		} else {
			results[i] = postStay(ctx, stays[i], hashes.of(stays[i].file), opt)
		}
		opt.event("stay", stays[i].id, stays[i].file, results[i].profile)
	})
	for _, r := range results {
		counts.add(r.profile)
	}
	return counts, results
}

func postStay(ctx context.Context, src staySource, hash string, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityStay, src.id, store.StepCreate)
	st := opt.Store
	out := jobResult{ar: outNone, routing: outNone}
	issue := func(severity, field, code, problem string) {
		out.problems = append(out.problems, Issue{Code: code, Entity: store.EntityStay, Field: field, File: src.file, Problem: problem, Severity: severity, SrcID: src.id})
	}
	o := func() outcome {
		if j, ok, err := st.Get(ctx, store.EntityStay, src.id, store.StepCreate); err != nil {
			issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		} else if ok && j.Status == store.Done {
			if j.FileHash != hash {
				issue(transform.SeverityWarning, "", "", "export changed since the stay was posted (stay record "+j.DstID+"); it is not updated")
			}
			return outSkipped
		}
		if missing := missingStayProfiles(ctx, src.stay, nil, st); len(missing) > 0 {
			j, err := st.Enqueue(ctx, store.EntityStay, src.id, store.StepCreate, src.file, hash)
			if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
				_, err = st.Wait(ctx, j, missing)
			}
			if err != nil {
				issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			issue(transform.SeverityWarning, "", "", "waits for profile(s) without a cloud ID: "+strings.Join(missing, ", "))
			return outWaiting
		}
		body, ps := transform.Stay(src.stay, stayOptions(opt.Reservation, profileID(st)))
		for _, p := range ps {
			issue(p.Severity, p.Field, p.Code, p.Problem)
		}
		if transform.HasErrors(ps) {
			return outInvalid
		}
		raw, err := json.Marshal(body)
		if err != nil {
			issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		if m := leftProfile.Find(raw); m != nil {
			issue(transform.SeverityError, "", "", "placeholder "+string(m)+" left in the body; not posted")
			return outInvalid
		}
		if !opt.take(ctx, src.file) {
			return outNotSent // post --limit used up, or stopped: the next run sends it
		}
		j, err := st.Enqueue(ctx, store.EntityStay, src.id, store.StepCreate, src.file, hash)
		if err == nil && j.Status == store.Waiting {
			j, err = st.Release(ctx, j)
		}
		if err == nil && j.Status != store.Done {
			j, err = st.Begin(ctx, j)
		}
		if err != nil {
			issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		if j.Status == store.Done {
			return outSkipped
		}
		rec := body.StayRecord.StayRecordsList[0]
		fail := func(cause string) outcome {
			cause = store.Scrub(cause)
			issue(transform.SeverityError, "", "", cause)
			if _, err := st.Fail(ctx, j, cause); err != nil {
				issue(transform.SeverityError, "", "", err.Error())
			}
			return outFailed
		}
		unknown := func(cause string) outcome {
			cause = store.Scrub(cause)
			issue(transform.SeverityError, "", "", cause+"; checked on the next run")
			if _, err := st.Unknown(ctx, j, cause); err != nil {
				issue(transform.SeverityError, "", "", err.Error())
			}
			return outUnfinished
		}
		done := func(o outcome, id string) outcome {
			if _, err := st.Done(ctx, j, id); err != nil {
				issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			return o
		}
		// The duplicate check: a stay record of the guest with this confirmation number.
		find := func() (string, bool, error) {
			hits, err := opt.Cloud.FindStayRecords(ctx, rec.GuestNameID, rec.ArrivalDate)
			if err != nil {
				return "", false, err
			}
			for _, h := range hits {
				if h.Confirmation == rec.ConfirmationNumber {
					return h.ID, true, nil
				}
			}
			return "", false, nil
		}
		if id, found, err := find(); err != nil {
			return fail("stay record search: " + err.Error() + "; tried again on the next run")
		} else if found {
			return done(outMatched, id)
		}
		id, err := opt.Cloud.CreateStayRecord(ctx, raw)
		switch {
		case err == nil && id == "":
			// Created, but the answer names no record: the search gives its ID.
			found := false
			if id, found, err = find(); err != nil || !found {
				return unknown("stay record created but not found by its confirmation number")
			}
		case err == nil:
		case ohip.Definite(err):
			return fail(err.Error())
		default:
			if id, found, ferr := find(); ferr == nil && found {
				return done(outCreated, id)
			}
			return unknown(err.Error())
		}
		if _, err := opt.Cloud.GetStayRecord(ctx, id); err != nil {
			issue(transform.SeverityWarning, "", "", "stay record "+id+" created but not read back: "+store.Scrub(err.Error()))
		}
		return done(outCreated, id)
	}()
	opt.Log("stay %s: %s", src.id, outcomeName(o))
	out.profile = o
	return out
}

// planStays plans the postStayRecord of each stay whose profiles exist (in the cloud or in
// this run); the others wait.
func planStays(ctx context.Context, p *Plan, stays []staySource, available map[string]bool, opt Options) error {
	if len(stays) == 0 {
		return nil
	}
	p.Stays = &Counts{}
	sopt := stayOptions(opt.Reservation, profileID(opt.Store))
	for _, s := range stays {
		if done, err := isDone(ctx, opt.Store, store.EntityStay, s.id); err != nil {
			return err
		} else if done {
			p.Stays.Skipped++
			p.addSkipped(ctx, opt.Store, store.EntityStay, s.id, s.file, skipNote(false, false))
			continue
		}
		if missing := missingStayProfiles(ctx, s.stay, available, opt.Store); len(missing) > 0 {
			p.Stays.Waiting++
			p.Waiting = append(p.Waiting, WaitingItem{File: s.file, Missing: missing, SrcID: s.id})
			continue
		}
		body, ps := transform.Stay(s.stay, sopt)
		p.addProblems(store.EntityStay, s.id, s.file, ps)
		if transform.HasErrors(ps) {
			p.Stays.Invalid++
			continue
		}
		p.Stays.Planned++
		p.Requests = append(p.Requests, Request{
			Entity: store.EntityStay, SrcID: s.id, File: s.file,
			Operation: "postStayRecord", Method: "POST", Path: "/crm/v1/stayRecord", Body: body,
		})
	}
	return nil
}
