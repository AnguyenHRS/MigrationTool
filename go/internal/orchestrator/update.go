package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 19: a record already in OPERA Cloud whose export changed is updated with the whole
// record from V5 (decisions.md 2026-10-31), when the setting updateChangedRecords is on and the
// entity's update is built. The version now in the cloud is the hash of its transformed body,
// kept in the StepUpdate job (seeded at the create), so an export that changed only
// cosmetically (OXI label, timestamps) sends nothing and a re-run never sends twice.

// bodyHash is the version of a transformed body (placeholders kept, so no card data).
func bodyHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// updateFunc sends the update of one record and reads it back; an error means it is not
// stored as sent. A PUT of the whole record is idempotent, so a job left inflight by a lost
// answer is sent again.
type updateFunc func(ctx context.Context, cloudID string, raw []byte) error

// change is a record whose create is done, met again in this run's export.
type change struct {
	entity, srcID, file, fileHash string
	label                         string    // "profile", "reservation", "rate plan", "block", "package"
	created                       store.Job // the done create job
	// raw is the transformed body of this export; nil when the entity's update is not built
	// (19d/19e), which then only warns.
	raw []byte
	// version, when set, is the record's version instead of bodyHash(raw) (profiles, phase 48).
	version string
	// embedded: a profile inside a reservation file, never updated (decisions.md 2026-10-10).
	embedded bool
	update   updateFunc // nil: not built yet
	// gate reads the cloud record before anything is queued; a reason means the record does
	// not take an update (a reservation in house or checked out): nothing is sent, the file
	// goes to UPDATE and no version is stored, so it is reported on every run.
	gate func(ctx context.Context, cloudID string) (reason string, err error)
	// verify, when set, checks a version recorded as sent against the cloud record; what it
	// reports differs is sent again (phase 19d: OPERA accepted a schedule update but dropped
	// its packages). Without it a recorded version is trusted.
	verify func(ctx context.Context, cloudID string) (diff string, err error)
	issue  func(severity, field, code, problem string)
	// stamped (profiles with the V5 ID stamp, phase 48): a changed export is updated also with
	// updateChangedRecords off, and an update begun earlier that did not finish (the update sent
	// right after a stamp or identity match) is sent again on an unchanged file.
	stamped bool
	// guard, when set, reads before a re-send is queued; a reason means the record is not sent
	// again (a cloud profile that holds more than one V5 profile, phase 48): a warning, nothing
	// sent. Only a re-send is guarded (phase 47, user 2026-11-29): a changed export and the update
	// right after a match are sent, so the V5 profile still in use updates a shared profile while
	// the old duplicates, whose exports never change, do not write onto it on every run.
	guard func(ctx context.Context, cloudID string) (reason string, err error)
	// resend: set when the record is sent again with resendUnchangedRecords (phase 47): its
	// export is unchanged, or its version is in OPERA Cloud already.
	resend bool
	// oxiLabel: the OXI label of the export (phase 59b, 0 = unknown), recorded with the version
	// sent; an export older than the version in OPERA Cloud is never sent.
	oxiLabel int64
}

// resends counts the records a run sends again with resendUnchangedRecords (phase 47), for the
// run warning. A nil counter counts nothing.
type resends struct{ n atomic.Int64 }

func (r *resends) add() {
	if r != nil {
		r.n.Add(1)
	}
}

func (r *resends) count() int {
	if r == nil {
		return 0
	}
	return int(r.n.Load())
}

// resendWarning is the run warning of resendUnchangedRecords (phase 47); "" when none.
func resendWarning(n int, verb string) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("resendUnchangedRecords is on: %d records already in OPERA Cloud are %s again", n, verb)
}

// updateChanged: unchanged export or the same version already in the cloud = skipped (sent
// again with resendUnchangedRecords, phase 47); changed = updated when allowed, else skipped
// with a warning that says why.
func updateChanged(ctx context.Context, opt PostOptions, c change) outcome {
	st := opt.Store
	// A copy inside a reservation file is never updated, and a record whose update is not built
	// (or whose new version is invalid: no raw) is not re-sent.
	again := opt.ResendUnchanged && !c.embedded && c.update != nil && c.raw != nil
	if c.created.FileHash == c.fileHash {
		if c.stamped && c.update != nil && c.raw != nil {
			if u, ok, err := st.Get(ctx, c.entity, c.srcID, store.StepUpdate); err == nil && ok && u.Status != store.Done {
				return sendUpdate(ctx, opt, c, true) // begun and not finished: sent again
			}
		}
		if again {
			return resendUpdate(ctx, opt, c)
		}
		return outSkipped
	}
	var h string
	if c.raw != nil {
		h = c.version
		if h == "" {
			h = bodyHash(c.raw)
		}
		if u, ok, err := st.Get(ctx, c.entity, c.srcID, store.StepUpdate); err == nil && ok && u.Status == store.Done && u.FileHash == h {
			if again {
				return resendUpdate(ctx, opt, c) // this version is in OPERA Cloud already: sent again
			}
			if c.verify == nil || !opt.UpdateChanged {
				return outSkipped // this version is in OPERA Cloud already
			}
			diff, err := c.verify(ctx, c.created.DstID)
			if err != nil {
				c.issue(transform.SeverityError, "", "", c.label+" update: check of "+c.created.DstID+": "+store.Scrub(err.Error())+"; tried again on the next run")
				return outUnfinished
			}
			if diff == "" {
				return outSkipped
			}
			cause := "this version was sent, but OPERA Cloud differs (" + diff + "); sent again"
			c.issue(transform.SeverityWarning, "", "", c.label+" "+c.created.DstID+": "+cause)
			if _, err := st.Reopen(ctx, u, cause); err != nil {
				c.issue(transform.SeverityError, "", "", err.Error())
				return outUpdateFailed // in OPERA Cloud, its version there differs (phase 37c)
			}
		}
	}
	if !opt.UpdateChanged && sentByUpdate(ctx, st, c.entity, c.srcID, c.oxiLabel, c.created) {
		return outSkipped // this export was sent by an update already (phase 59b, L1): no change
	}
	what := "export changed since the " + c.label + " was posted (cloud ID " + c.created.DstID + ")"
	switch {
	case c.embedded:
		c.issue(transform.SeverityWarning, "", "", what+"; a profile inside a reservation file is never updated (decisions.md 2026-10-10)")
		return outSkipped
	case !opt.UpdateChanged && !c.stamped:
		c.issue(transform.SeverityWarning, "", "", what+"; it is not updated (setting updateChangedRecords is off): the file goes to UPDATE")
		return outChanged
	case c.update == nil || c.raw == nil:
		c.issue(transform.SeverityWarning, "", "", what+"; it is not updated (updating a "+c.label+" is not built yet, phase 19): the file goes to UPDATE")
		return outChanged
	}
	if c.gate != nil {
		reason, err := c.gate(ctx, c.created.DstID)
		if err != nil {
			c.issue(transform.SeverityError, "", "", c.label+" update: read "+c.created.DstID+": "+store.Scrub(err.Error())+"; tried again on the next run")
			return outUnfinished
		}
		if reason != "" {
			c.issue(transform.SeverityWarning, "", "", what+"; it is not updated ("+reason+"): the file goes to UPDATE")
			return outChanged
		}
	}
	return sendUpdate(ctx, opt, c, true)
}

// resendUpdate sends a done record again (setting resendUnchangedRecords, phase 47): the gate
// still holds (a reservation in house or checked out is not sent), then the update path. The
// export did not change, so a record the gate refuses is skipped, not set aside to UPDATE.
func resendUpdate(ctx context.Context, opt PostOptions, c change) outcome {
	c.resend = true
	if c.gate != nil {
		reason, err := c.gate(ctx, c.created.DstID)
		if err != nil {
			c.issue(transform.SeverityError, "", "", c.label+" update: read "+c.created.DstID+": "+store.Scrub(err.Error())+"; tried again on the next run")
			return outUnfinished
		}
		if reason != "" {
			c.issue(transform.SeverityWarning, "", "", c.label+" "+c.created.DstID+" not sent again ("+reason+"; setting resendUnchangedRecords)")
			return outSkipped
		}
	}
	return sendUpdate(ctx, opt, c, true)
}

// sendUpdate sends the update of c and records its version: the guard first (a re-send only),
// then (with slot) a record-limit slot, the StepUpdate job, the update and its read-back.
// Without slot it is the update right after a match, which used the create's slot (phase 48).
func sendUpdate(ctx context.Context, opt PostOptions, c change, slot bool) outcome {
	st := opt.Store
	h := c.version
	if h == "" {
		h = bodyHash(c.raw)
	}
	if c.guard != nil && c.resend {
		reason, err := c.guard(ctx, c.created.DstID)
		if err != nil {
			c.issue(transform.SeverityError, "", "", c.label+" update: check of "+c.created.DstID+": "+store.Scrub(err.Error())+"; tried again on the next run")
			return outUnfinished
		}
		if reason != "" {
			c.issue(transform.SeverityWarning, "", "", c.label+" "+c.created.DstID+" not sent again: "+reason)
			return outSkipped
		}
	}
	// The run leaves an older export out before this (dropOlder); checked again here, where every
	// update is sent from, so no path can send one (phase 59b).
	if stored, older, err := olderThanCloud(ctx, st, c.entity, c.srcID, c.oxiLabel); err != nil {
		c.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	} else if older {
		c.issue(transform.SeverityWarning, "", "", olderProblem(c.label, c.oxiLabel, stored, c.created.DstID))
		return outSkipped
	}
	if slot && !opt.take(ctx, c.file) {
		return outNotSent // an update uses a slot like a create (user, 2026-11-07)
	}
	ctx = store.WithJob(ctx, c.entity, c.srcID, store.StepUpdate)
	if c.resend {
		// The version sent last is done: reopened only now, after the slot, so a record the
		// limit leaves out keeps its done update (a pending one would hold a reservation's
		// routing and re-send a stamped profile on the next run).
		if u, ok, err := st.Get(ctx, c.entity, c.srcID, store.StepUpdate); err != nil {
			c.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		} else if ok && u.Status == store.Done {
			if _, err := st.Reopen(ctx, u, "sent again (setting resendUnchangedRecords)"); err != nil {
				c.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
		}
	}
	j, err := st.Requeue(ctx, c.entity, c.srcID, store.StepUpdate, c.file, h, c.oxiLabel)
	if err != nil {
		c.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	if j.Status == store.Done {
		return outSkipped
	}
	if j, err = st.Begin(ctx, j); err != nil {
		c.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	if c.resend {
		opt.resent.add()
	}
	if err := c.update(ctx, c.created.DstID, c.raw); err != nil {
		text := store.Scrub(err.Error())
		var rb readBackErr
		if ohip.Definite(err) || errors.As(err, &rb) {
			st.Fail(ctx, j, text)
			c.issue(transform.SeverityError, "", "", c.label+" update: "+text)
			return outUpdateFailed // in OPERA Cloud, the update refused: UPDATE (phase 37c, 37f)
		}
		st.Unknown(ctx, j, text)
		c.issue(transform.SeverityError, "", "", c.label+" update outcome unknown ("+text+"); sent again on the next run")
		return outUnfinished
	}
	if _, err := st.Done(ctx, j, c.created.DstID); err != nil {
		c.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	return outUpdated
}

// compareFunc reads the cloud record and lists how it differs from this export ("" = as V5 has
// it), with the checks the update's read-back uses.
type compareFunc func(ctx context.Context, cloudID string) (diff string, err error)

// updateMatched (phase 59h, docs/update-consistency-review.md L2, decision Q5): a reservation
// found by its PMSID or a block found by its code is not taken as up to date. With
// updateChangedRecords on it is read and compared with this export: the update is sent only when
// it differs, and this export's version is recorded either way, so an unchanged re-run sends
// nothing. It uses the create's slot (as the profile match update, phase 48). A record whose
// status takes no update (gate) keeps no version: it is compared again on the next run.
// Outcomes: updated (it differed), skipped (as V5 has it, or not compared), or a failure.
func updateMatched(ctx context.Context, opt PostOptions, c change, compare compareFunc) outcome {
	if c.gate != nil {
		reason, err := c.gate(ctx, c.created.DstID)
		if err != nil {
			c.issue(transform.SeverityError, "", "", c.label+" found in OPERA Cloud ("+c.created.DstID+"): read: "+store.Scrub(err.Error())+"; compared on the next run")
			return outUnfinished
		}
		if reason != "" {
			c.issue(transform.SeverityWarning, "", "", c.label+" found in OPERA Cloud ("+c.created.DstID+") is not compared with this export ("+reason+")")
			return outSkipped
		}
	}
	diff, err := compare(ctx, c.created.DstID)
	if err != nil {
		c.issue(transform.SeverityError, "", "", c.label+" found in OPERA Cloud ("+c.created.DstID+"): compare: "+store.Scrub(err.Error())+"; compared on the next run")
		return outUnfinished
	}
	if diff != "" {
		c.issue(transform.SeverityWarning, "", "", c.label+" found in OPERA Cloud ("+c.created.DstID+") differs from this export ("+diff+"): updated")
		return sendUpdate(ctx, opt, c, false)
	}
	c.update = func(context.Context, string, []byte) error { return nil } // as V5 has it: only the version is recorded
	if o := sendUpdate(ctx, opt, c, false); o != outUpdated {
		return o
	}
	return outSkipped
}

// matchOpen reports whether a done create job matched in OPERA Cloud (phase 59h) still waits for
// its compare: no version recorded (its update failed or is unfinished, or it was matched while
// updateChangedRecords was off). A match made before 59h carries no mark and is not compared.
func matchOpen(ctx context.Context, st *store.Store, created store.Job) bool {
	if created.Mark != store.MarkMatched || created.Status != store.Done {
		return false
	}
	u, ok, err := st.Get(ctx, created.Entity, created.SrcID, store.StepUpdate)
	return err == nil && (!ok || u.Status != store.Done)
}

// matchOpenProblem is the dry run's warning on a record matched in OPERA Cloud whose compare did
// not finish (matchOpen): the post compares it although its export is unchanged (phase 59h).
func matchOpenProblem(what, key, dstID, read, write string) string {
	return what + " found in OPERA Cloud by " + key + " (cloud ID " + dstID + ") is not compared with its export yet: the post reads it (" +
		read + ") and updates it only when it differs (" + write + ")"
}

// matchWarning is the dry run's run warning of phase 59h: with updateChangedRecords on, a
// reservation or block planned as a create may be found in OPERA Cloud at post time (the dry run
// reads no cloud); it is then compared with its export and updated when different. "" when the
// setting is off or no reservation or block create is planned.
func matchWarning(updateChanged bool, p *Plan) string {
	blocks := 0
	if p.Blocks != nil {
		blocks = p.Blocks.Planned
	}
	if !updateChanged || p.Reservations.Planned+blocks == 0 {
		return ""
	}
	return fmt.Sprintf("%d reservation and %d block creates planned: the post first searches OPERA Cloud by PMSID / block code; "+
		"one found there is compared with its export and updated when different (Update changed records is on)", p.Reservations.Planned, blocks)
}

// keepMatched is the outcome of a record matched in this run after updateMatched: matched, unless
// the update failed or its outcome is unknown.
func keepMatched(o outcome) outcome {
	switch o {
	case outUpdateFailed, outUnfinished, outFailed:
		return o
	}
	return outMatched
}

// readBackErr: OHIP accepted the update but the read-back differs. That is a definite
// failure (the job fails; the next post reads the cloud again), not a lost answer.
type readBackErr struct{ text string }

func (e readBackErr) Error() string { return e.text }

func readBackError(text string) error { return readBackErr{text} }

// profileVersion is the version of a profile body (phase 48): its hash without the note fields
// added in 48 (transform.VersionBody), so a profile posted before 48 is not changed by them.
func profileVersion(b *transform.ProfileBody) string {
	raw, err := json.Marshal(transform.VersionBody(b))
	if err != nil {
		return "" // a body that marshalled for posting marshals here too
	}
	return bodyHash(raw)
}

// profileSeed is versionSeed for a profile just created.
func profileSeed(file string, b *transform.ProfileBody, label int64) *store.VersionSeed {
	return &store.VersionSeed{File: file, Hash: profileVersion(b), Label: label}
}

// versionSeed is the version of a record just created (its body) and the OXI label of its export
// (phase 59b), recorded with its cloud ID in one transaction (store.DoneSeed), so the next export
// of it sends an update only when its content changed, and never when it is older.
func versionSeed(file string, raw []byte, label int64) *store.VersionSeed {
	if raw == nil {
		return nil
	}
	return &store.VersionSeed{File: file, Hash: bodyHash(raw), Label: label}
}

// profileUpdater (phase 19b): read the cloud profile, remove the notes whose text changed and the
// duplicate addresses, phones, e-mails and notes (phase 59d) (own PUT, read back), send the whole profile with the cloud ids of its sub-records, read back.
// Every attempt starts from a fresh read, so a run after a failure or a lost answer carries the
// ids of what the earlier one stored and never adds a sub-record twice.
//
// addOnly (phase 48): a cloud profile this store did not create gets transform.ProfileAddOnly
// instead, one PUT of what OPERA Cloud lacks (none when it lacks nothing), read back.
func profileUpdater(opt PostOptions, issue func(severity, field, code, problem string), addOnly bool) updateFunc {
	return func(ctx context.Context, cloudID string, raw []byte) error {
		var body transform.ProfileBody
		if err := json.Unmarshal(raw, &body); err != nil {
			return fmt.Errorf("profile body: %w", err)
		}
		read := func() (transform.CloudProfile, error) {
			got, err := opt.Cloud.ProfileForUpdate(ctx, cloudID)
			if err != nil {
				return transform.CloudProfile{}, err
			}
			return transform.ParseCloudProfile(got)
		}
		cloud, err := read()
		if err != nil {
			return err
		}
		if addOnly {
			add, want, ps := transform.ProfileAddOnly(&body, cloud, cloudID, opt.Profile.HotelID)
			for _, pr := range ps {
				issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
			}
			if add == nil {
				return nil // OPERA Cloud has all of it
			}
			data, err := json.Marshal(add)
			if err != nil {
				return err
			}
			// Everything it holds is new (no ids): a repeat would add it twice.
			if err := opt.Cloud.UpdateProfile(ohip.NoRepeat(ctx), cloudID, data); err != nil {
				return err
			}
			after, err := read()
			if err != nil {
				return err
			}
			if diff := transform.CheckUpdate(want, after); len(diff) > 0 {
				return readBackError("putProfile accepted the add-only update but the read-back differs: " + strings.Join(diff, "; "))
			}
			return nil
		}
		removals, update, want, ps := transform.ProfileUpdate(&body, cloud, cloudID, opt.Profile.HotelID)
		for _, pr := range ps {
			issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		put := func(b transform.PutProfileBody) error {
			data, err := json.Marshal(b)
			if err != nil {
				return err
			}
			return opt.Cloud.UpdateProfile(ctx, cloudID, data)
		}
		if removals != nil {
			if err := put(*removals); err != nil {
				return fmt.Errorf("note or duplicate removal: %w", err)
			}
			after, err := read()
			if err != nil {
				return err
			}
			if diff := transform.RemovedGone(want, after); len(diff) > 0 {
				return readBackError("putProfile accepted the removal but " + strings.Join(diff, "; "))
			}
		}
		uctx := ctx
		if profileAdds(want, cloud) {
			uctx = ohip.NoRepeat(ctx) // a new sub-record has no id: a repeat would add it twice
		}
		data, err := json.Marshal(update)
		if err != nil {
			return err
		}
		if err := opt.Cloud.UpdateProfile(uctx, cloudID, data); err != nil {
			return err
		}
		after, err := read()
		if err != nil {
			return err
		}
		if diff := transform.CheckUpdate(want, after); len(diff) > 0 {
			return readBackError("putProfile accepted the update but the read-back differs: " + strings.Join(diff, "; "))
		}
		return nil
	}
}

// profileAdds reports whether a profile update adds a sub-record (one without a cloud id):
// more records expected after it than the cloud holds once the changed notes are removed.
// Such a PUT is sent under ohip.NoRepeat (phase 32l, review H2); the next run reads first.
func profileAdds(want transform.UpdateExpect, cloud transform.CloudProfile) bool {
	for k, n := range want.Counts {
		have := len(cloud.Records[k]) - len(want.Removed[k]) // changed notes and duplicates go first
		if n > have {
			return true
		}
	}
	return false
}

// reservationAdds is profileAdds for a reservation update: a new note, trace, alert, package
// or preference.
func reservationAdds(want transform.ReservationUpdateExpect, cloud transform.CloudReservation) bool {
	for k, n := range want.Counts {
		have := len(cloud.Records[k])
		if k == "package" {
			have = len(cloud.Packages)
		}
		if n > have {
			return true
		}
	}
	for _, k := range want.Preferences {
		if !slices.Contains(cloud.Preferences, k) {
			return true
		}
	}
	return false
}

// adoptVersion: the first post that sees a record resolved by hand (phase 23c) records the
// export's version on its create job and sends nothing; only an export that changes after this
// is an update (user, 2026-11-14).
func adoptVersion(ctx context.Context, st *store.Store, j store.Job, hash string, issue func(severity, field, code, problem string)) outcome {
	if _, err := st.AdoptVersion(ctx, j, hash); err != nil {
		issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	return outSkipped
}
