package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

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
	// embedded: a profile inside a reservation file, never updated (decisions.md 2026-10-10).
	embedded bool
	update   updateFunc // nil: not built yet
	issue    func(severity, field, code, problem string)
}

// updateChanged: unchanged export or the same version already in the cloud = skipped; changed
// = updated when allowed, else skipped with a warning that says why.
func updateChanged(ctx context.Context, opt PostOptions, c change) outcome {
	if c.created.FileHash == c.fileHash {
		return outSkipped
	}
	st := opt.Store
	var h string
	if c.raw != nil {
		h = bodyHash(c.raw)
		if u, ok, err := st.Get(ctx, c.entity, c.srcID, store.StepUpdate); err == nil && ok && u.Status == store.Done && u.FileHash == h {
			return outSkipped // this version is in OPERA Cloud already
		}
	}
	what := "export changed since the " + c.label + " was posted (cloud ID " + c.created.DstID + ")"
	switch {
	case c.embedded:
		c.issue(transform.SeverityWarning, "", "", what+"; a profile inside a reservation file is never updated (decisions.md 2026-10-10)")
		return outSkipped
	case !opt.UpdateChanged:
		c.issue(transform.SeverityWarning, "", "", what+"; it is not updated (setting updateChangedRecords is off): the file goes to UPDATE")
		return outChanged
	case c.update == nil || c.raw == nil:
		c.issue(transform.SeverityWarning, "", "", what+"; it is not updated (updating a "+c.label+" is not built yet, phase 19): the file goes to UPDATE")
		return outChanged
	}
	ctx = store.WithJob(ctx, c.entity, c.srcID, store.StepUpdate)
	j, err := st.Requeue(ctx, c.entity, c.srcID, store.StepUpdate, c.file, h)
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
	if err := c.update(ctx, c.created.DstID, c.raw); err != nil {
		text := store.Scrub(err.Error())
		if ohip.Definite(err) {
			st.Fail(ctx, j, text)
			c.issue(transform.SeverityError, "", "", c.label+" update: "+text)
			return outFailed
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

// seedVersion records the body of a record just created as the version in OPERA Cloud, so
// the next export of it sends an update only when its content changed.
func seedVersion(ctx context.Context, opt PostOptions, entity, srcID, file string, raw []byte, cloudID string) {
	if err := opt.Store.Seed(ctx, entity, srcID, store.StepUpdate, file, bodyHash(raw), cloudID); err != nil {
		opt.Log("warning: %s %s: version not recorded: %v", entity, srcID, err)
	}
}

// The updates of phase 19b-e; nil until each is built, so a changed record is only reported.
func profileUpdater(PostOptions) updateFunc     { return nil }
func reservationUpdater(PostOptions) updateFunc { return nil }
