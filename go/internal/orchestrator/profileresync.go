package orchestrator

import (
	"context"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 59d (docs/update-consistency-review.md U4, L3; decisions.md 2026-12-06 and 2026-12-07):
// a profile's own steps follow its newest export. A done step job stays done whatever the file
// (store.Enqueue), so a profile updated from a changed export opens them again here, the way
// resPoster.resync does for a reservation. Each step then reads OPERA Cloud, deletes what the
// export no longer has (when the profile may be pruned), adds what is missing and reads back.

// profileSteps are the steps a changed export opens again. The AR account is among them only
// with the setting arAccounts (the step does not run without it).
var profileSteps = []string{store.StepKeywords, store.StepPreferences, store.StepNegotiatedRates, store.StepCommissionAccount, store.StepProfileRouting, store.StepARAccount}

// resyncs tells whether the outcome of a done profile's change lets its steps follow the
// export: not set aside, not failed, not left unfinished, and only where an update is allowed
// (updateChangedRecords, or the stamp, which updates a profile also with the setting off).
func (p *poster) resyncs(o outcome) bool {
	if p.src.embedded || (!p.opt.UpdateChanged && p.opt.StampType == "") {
		return false
	}
	return o == outUpdated || o == outSkipped || o == outMatched
}

// resyncSteps opens the profile's existing step jobs again for this file. store.Requeue keeps
// a job done with the same file hash done, so an unchanged export makes no call; an older export
// than the one in OPERA Cloud opens nothing (phase 59b keeps it out of the run before this).
func (p *poster) resyncSteps(ctx context.Context, hash string) {
	st := p.opt.Store
	label := p.src.profile.Label
	if _, older, err := olderThanCloud(ctx, st, store.EntityProfile, p.src.v5, label); err != nil || older {
		return
	}
	for _, step := range profileSteps {
		if step == store.StepARAccount && !p.opt.ARAccounts {
			continue
		}
		if _, ok, err := st.Get(ctx, store.EntityProfile, p.src.v5, step); err != nil || !ok {
			continue
		}
		if _, err := st.Requeue(ctx, store.EntityProfile, p.src.v5, step, p.src.file, hash, label); err != nil {
			p.issue(transform.SeverityError, "", "", step+": "+err.Error())
		}
	}
}

// open tells whether a step job of the profile exists and is not done: a step opened again by
// resyncSteps (or one that failed or did not finish) runs even when the export has no value for
// it any more, so the values OPERA Cloud still holds are deleted.
func (p *poster) open(ctx context.Context, step string) bool {
	j, ok, err := p.opt.Store.Get(ctx, store.EntityProfile, p.src.v5, step)
	return err == nil && ok && j.Status != store.Done
}

// mayPrune tells whether the steps of a profile may delete what its export no longer has
// (decisions.md 2026-12-07 (2)): never for a copy inside a reservation or block file (it may hold
// less than the profile's own file), never for a profile the job store matched rather than
// created (phase 48: add-only).
func mayPrune(ctx context.Context, opt PostOptions, src profileSource) bool {
	if src.embedded || opt.Store == nil {
		return false
	}
	j, ok, err := opt.Store.Get(ctx, store.EntityProfile, src.v5, store.StepCreate)
	if err != nil || !ok || j.Status != store.Done {
		return false
	}
	here, err := createdHere(ctx, opt.Store, j)
	return err == nil && here
}

// deleted is the warning of one value deleted from a profile because its export no longer has it.
func (p *poster) deleted(field, what, profileID string) {
	p.issue(transform.SeverityWarning, field, "", what+" deleted from profile "+profileID+": the V5 export no longer has it")
}

// noARNumber closes an AR account job opened again by a changed export that has no AR number any
// more: the account is kept (decisions.md 2026-12-07 (5)), with a warning.
func (p *poster) noARNumber(ctx context.Context) outcome {
	st := p.opt.Store
	j, ok, err := st.Get(ctx, store.EntityProfile, p.src.v5, store.StepARAccount)
	if err != nil || !ok || j.Status == store.Done || j.DstID == "" {
		return outNone
	}
	p.issue(transform.SeverityWarning, "mfARNumber", "", "the V5 export has no AR number any more; AR account "+j.DstID+" is kept in OPERA Cloud")
	if j, err = st.Begin(ctx, j); err == nil {
		_, err = st.Done(ctx, j, j.DstID)
	}
	if err != nil {
		p.issue(transform.SeverityError, "mfARNumber", "", err.Error())
		return outFailed
	}
	return outMatched
}
