package orchestrator

import (
	"context"
	"encoding/json"
	"slices"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// commissionAccount makes sure the travel agent has its commission account at the hotel (phase
// 17m). OPERA Cloud drops commissionInfoList in the create body, so it is sent after the create.
// The account is read first: the same code and bank account at this hotel is matched and not sent
// again. Another account at the hotel (another code or bank account) is deleted
// (deleteProfileCommissionAccount), then the new one is added (postProfileCommissionAccount).
// setProfileCommissionAccount is not called: UAT refused a changed code on an account the tool had
// added ("Profile commission account not found.", phase 62e), and it never changed a bank account.
// Read back after (a 2xx alone is not proof on UAT). Phase 59d: wantPtr nil = the export has no
// commission account any more (its job was opened by a changed export): on a profile it may prune,
// the account at this hotel is deleted; otherwise nothing is sent.
func (p *poster) commissionAccount(ctx context.Context, profileID string, wantPtr *transform.CommissionAccount, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityProfile, p.src.v5, store.StepCommissionAccount)
	st := p.opt.Store
	const field = "ResortCommissions/ResortCommission"
	var want transform.CommissionAccount
	if wantPtr != nil {
		want = *wantPtr
	}
	j, err := st.Enqueue(ctx, store.EntityProfile, p.src.v5, store.StepCommissionAccount, p.src.file, hash)
	if err != nil {
		p.issue(transform.SeverityError, field, want.Code, err.Error())
		return outFailed
	}
	if j.Status == store.Done {
		return outSkipped
	}
	first := readFirst(p.clean, j)
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, field, want.Code, err.Error())
		return outFailed
	}
	unknown := func(cause string) outcome {
		cause = store.Scrub(cause)
		p.issue(transform.SeverityError, field, want.Code, cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, want.Code, err.Error())
		}
		return outUnfinished
	}
	fail := func(cause string) outcome {
		p.issue(transform.SeverityError, field, want.Code, cause)
		if _, err := st.Fail(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, want.Code, err.Error())
		}
		return outFailed
	}
	done := func(o outcome) outcome {
		if _, err := st.Done(ctx, j, profileID); err != nil {
			p.issue(transform.SeverityError, field, want.Code, err.Error())
			return outFailed
		}
		return o
	}
	hotel := p.opt.Profile.HotelID
	there := func(have []ohip.CommissionAccountKey) bool {
		return slices.ContainsFunc(have, func(k ohip.CommissionAccountKey) bool {
			return (k.HotelID == "" || k.HotelID == hotel) && k.BankAccount == want.BankAccount && k.Code == want.Code
		})
	}
	read := func() ([]ohip.CommissionAccountKey, error) {
		return p.opt.Cloud.ProfileCommissionAccounts(ctx, profileID)
	}
	var have []ohip.CommissionAccountKey
	if first {
		if have, err = read(); err != nil {
			return unknown("commission account: read profile " + profileID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "profile", p.src.v5, "commission account")
	}
	if wantPtr == nil {
		return p.dropCommission(ctx, profileID, have, first, read, fail, unknown, done)
	}
	if there(have) {
		return done(outMatched)
	}
	removed := "" // the accounts deleted before the add, named if the add does not succeed
	for _, k := range have {
		if k.HotelID != "" && k.HotelID != hotel {
			continue
		}
		if k.HotelID == "" {
			k.HotelID = hotel
		}
		switch err := p.opt.Cloud.DeleteProfileCommissionAccount(ctx, profileID, k); {
		case err == nil:
			removed += "commission account " + k.Code + " (bank account " + k.BankAccount + ") was deleted, the new one is not there yet: "
		case ohip.Definite(err) && !isLocked(err):
			return fail(removed + "commission account " + k.Code + " (bank account " + k.BankAccount + "): delete before the new one: " + store.Scrub(err.Error()))
		default:
			return unknown(removed + "commission account " + k.Code + " (bank account " + k.BankAccount + "): delete: " + err.Error())
		}
	}
	body := transform.NewAddCommissionAccountBody(hotel, profileID, want)
	raw, err := json.Marshal(body)
	if err != nil {
		return fail(err.Error())
	}
	switch err := p.opt.Cloud.AddProfileCommissionAccount(ctx, profileID, raw); {
	case err == nil:
	case ohip.Definite(err) && !isLocked(err):
		return fail(removed + store.Scrub(err.Error()))
	default:
		return unknown(removed + err.Error())
	}
	if have, err = read(); err != nil {
		return unknown("commission account: read profile " + profileID + ": " + err.Error())
	}
	if !there(have) {
		return fail("commission account " + want.Code + " (bank account " + want.BankAccount + ") was accepted by OHIP but is not on profile " + profileID)
	}
	return done(outCreated)
}

// dropCommission deletes the commission account at this hotel of a profile whose export has none
// any more (phase 59d), with the delete already verified on UAT (17m), then reads back.
func (p *poster) dropCommission(ctx context.Context, profileID string, have []ohip.CommissionAccountKey, first bool,
	read func() ([]ohip.CommissionAccountKey, error), fail, unknown func(string) outcome, done func(outcome) outcome) outcome {
	const field = "ResortCommissions/ResortCommission"
	hotel := p.opt.Profile.HotelID
	at := func(k ohip.CommissionAccountKey) bool { return k.HotelID == "" || k.HotelID == hotel }
	if !p.prune || !first || !slices.ContainsFunc(have, at) {
		return done(outMatched)
	}
	for _, k := range have {
		if !at(k) {
			continue
		}
		if k.HotelID == "" {
			k.HotelID = hotel
		}
		switch err := p.opt.Cloud.DeleteProfileCommissionAccount(ctx, profileID, k); {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail("commission account " + k.Code + " (bank account " + k.BankAccount + "): delete: " + store.Scrub(err.Error()))
		default:
			return unknown("commission account " + k.Code + " (bank account " + k.BankAccount + "): delete: " + err.Error())
		}
		p.deleted(field, "commission account "+k.Code+" (bank account "+k.BankAccount+")", profileID)
	}
	have, err := read()
	if err != nil {
		return unknown("commission account: read profile " + profileID + ": " + err.Error())
	}
	if i := slices.IndexFunc(have, at); i >= 0 {
		return fail("commission account " + have[i].Code + ": the delete was accepted by OHIP but it is still on profile " + profileID)
	}
	return done(outUpdated) // deleted, nothing created: counted and logged as updated
}
