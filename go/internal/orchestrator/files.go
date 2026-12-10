package orchestrator

import (
	"context"
	"time"

	"oxi2ohip/internal/store"
)

// File outcomes of a post, for sorting the export folder (decisions.md 2026-10-23, 2026-11-24):
// the desktop app moves each file into Success, Failed, Failed_update, Pending, Ignore or UPDATE under the
// folder; only a file the run did not send (FileNotSent) stays in the folder, so a post of every
// record leaves it empty.
const (
	FileSuccess = "Success" // every record of the file is in OPERA Cloud (created, matched, done before)
	// FileFailed: a record of the file, or one of its own steps, was refused or is invalid
	// (decisions.md 2026-11-24, replaces 2026-11-06 (2)). "Post failed files again" moves it back.
	FileFailed = "Failed"
	// FileFailedUpdate: the file's records are in OPERA Cloud and the update from this newer
	// export was refused or read back different (phase 37c): sorted into UPDATE (phase 37f), apart
	// from the files whose record never reached OPERA Cloud. Moved back like Failed.
	FileFailedUpdate = "FailedUpdate"
	// FilePending: a record or one of its steps waits for something (a profile, a block, the
	// business date) or its outcome is unknown; the job store takes it on a later post.
	FilePending = "Pending"
	// FileNotSent: the run did not send the file (a stop, post --limit): it stays in the folder
	// for the next post.
	FileNotSent = "NotSent"
	// FileIgnore: nothing in the file can be migrated any more (a package whose details all
	// ended before the business date, a reservation that departs by it; decisions.md
	// 2026-10-25), so it is set aside, never posted.
	FileIgnore = "Ignore"
	// FileUpdate: a record of the file is in OPERA Cloud already and its export changed, while
	// Update changed records is No (or the entity's update is not built): set aside into UPDATE
	// for a later batch (phase 19).
	FileUpdate = "Update"
)

// fileRank orders the outcomes: the worst of a file's records wins. NotSent is above Pending so
// a file with a record still to send stays in the folder; Failed is above all, then
// FailedUpdate (a file with a record that is not in OPERA Cloud is Failed).
var fileRank = map[string]int{FileIgnore: 0, FileSuccess: 0, FileUpdate: 1, FilePending: 2, FileNotSent: 3, FileFailedUpdate: 4, FileFailed: 5}

// fileOutcomes folds every job outcome of a run into its source file.
type fileOutcomes map[string]string

func newFileOutcomes(files []string) fileOutcomes {
	f := fileOutcomes{}
	for _, name := range files {
		f[name] = "" // no outcome yet: NotSent at the end
	}
	return f
}

func (f fileOutcomes) set(file, outcome string) {
	cur, ok := f[file]
	if !ok {
		return // a file of an earlier run (a block link found in the store)
	}
	if cur == "" || fileRank[outcome] > fileRank[cur] {
		f[file] = outcome
	}
}

// fileOutcome is the file outcome of one job outcome: failed or invalid → Failed; a refused
// update of a record in OPERA Cloud → Pending (phase 39b); waiting or unfinished → Pending; not sent → NotSent; a past stay → Ignore; changed → Update; the rest
// (created, matched, skipped, nothing to do) → Success.
func fileOutcome(o outcome) string {
	switch o {
	case outFailed, outInvalid:
		return FileFailed
	case outUpdateFailed:
		// The record is in OPERA Cloud and only its update was refused: it waits for the next
		// post like any other step of a created record (phase 39b, user; was UPDATE, 37f).
		return FilePending
	case outWaiting, outUnfinished:
		return FilePending
	case outNotSent:
		return FileNotSent
	case outPast, outIgnored:
		return FileIgnore
	case outChanged:
		return FileUpdate
	}
	return FileSuccess
}

// FolderGroup folds a file outcome into the three groups Step 5 shows (phase 41b, user
// 2026-11-27): Failed and FailedUpdate → Failed; Pending, UPDATE and Ignore → Pending; Success →
// Success; NotSent (stays in the folder) and "" → "".
func FolderGroup(o string) string {
	switch o {
	case FileSuccess:
		return FileSuccess
	case FileFailed, FileFailedUpdate:
		return FileFailed
	case FilePending, FileUpdate, FileIgnore:
		return FilePending
	}
	return ""
}

// recordFolder is the group one finished record sends its file to (phase 41b), by the rules of
// note and settleInCloud: its own record not in OPERA Cloud → Failed; in OPERA Cloud with a step
// refused, waiting or unfinished, or set aside or ignored → Pending; else Success.
func recordFolder(r jobResult) string {
	own := fileOutcome(r.profile)
	if own == FileFailed || own == FileNotSent {
		return FolderGroup(own)
	}
	g := FolderGroup(own)
	for _, o := range []outcome{r.ar, r.routing, r.fixed, r.keywords, r.preferences, r.negotiated, r.commission, r.profileRouting} {
		if o == outNone {
			continue
		}
		if s := fileOutcome(o); s == FileFailed || s == FilePending {
			g = FilePending // the record is in OPERA Cloud: a refused step waits (settleInCloud)
		}
	}
	return g
}

// note records one job outcome of the file's own record or of one of its own steps (routing,
// fixed charges, AR account, keywords, preferences, negotiated rates, commission,
// relationships): a refused step makes the file Failed too (decisions.md 2026-11-24).
func (f fileOutcomes) note(file string, o outcome) {
	f.set(file, fileOutcome(o))
}

// noteEmbedded records an outcome of a profile inside a reservation or block file. It is not
// that file's record (decisions.md 2026-11-06 (1)): its failed create or step only makes the
// file wait (Pending); the error stays in the problems and the store retries it.
func (f fileOutcomes) noteEmbedded(file string, o outcome) {
	if o == outFailed || o == outInvalid || o == outUpdateFailed {
		f.set(file, FilePending)
		return
	}
	f.note(file, o)
}

// ignoreOlder sorts the older messages of a record to Ignore: never posted, whatever the newest
// message's outcome (profiles and blocks phase 59a, reservations, rates and packages 59i; user
// 2026-12-06). Left in Failed, Pending or UPDATE, an older file could be posted alone later over
// the newer data. A file that also holds a record the run posts (kept: a share message whose main
// guest is superseded but whose sharer is posted from it) keeps that record's outcome.
func (f fileOutcomes) ignoreOlder(kept map[string]bool, files []string) {
	for _, s := range files {
		if _, ok := f[s]; ok && !kept[s] {
			f[s] = FileIgnore
		}
	}
}

// follow gives files of the same V5 reservation ID that are not one of its versions (phase 39b:
// a cancelled message with cancellationSync off) the posted file's outcome, so "Post failed files
// again" brings them back together. Older messages no longer follow (phase 59i): ignoreOlder.
func (f fileOutcomes) follow(file string, superseded []string) {
	o := f[file]
	if o == "" {
		o = FileNotSent
	}
	for _, s := range superseded {
		f.set(s, o)
	}
}

// notePostPhases adds the steps run after the reservations. Block link and cancel come from
// the store, where each job ended. Room routing, share join and check-in come from the steps the
// run's reservations need (phase 21a); a job of a step the record no longer needs holds no file.
// A step that is not done sorts its files by its job (stepFileOutcome): failed → Failed,
// waiting or unfinished → Pending, not started after a stop → NotSent (decisions.md 2026-11-24).
func (f fileOutcomes) notePostPhases(ctx context.Context, st *store.Store, needed []neededStep) {
	for _, n := range needed {
		j, ok, err := st.Get(ctx, store.EntityReservation, n.rid, n.step)
		if err == nil && ok && j.Status == store.Done {
			continue
		}
		o := FilePending // no job or unreadable: a later post takes it
		if err == nil && ok {
			o = stepFileOutcome(j)
		}
		for _, file := range n.files {
			f.set(file, o)
		}
	}
	jobs, err := st.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return
	}
	for _, j := range jobs {
		if j.Step != store.StepBlockLink && j.Step != store.StepCancel {
			continue
		}
		if j.Status == store.Done {
			f.set(j.File, FileSuccess)
		} else {
			f.set(j.File, stepFileOutcome(j))
		}
	}
}

// stepFileOutcome is the file outcome of a step job that is not done: failed → Failed; pending
// without a wait (a step a stop left, phase 21a (4)) → NotSent; waiting, inflight or pending
// with a wait → Pending.
func stepFileOutcome(j store.Job) string {
	switch {
	case j.Status == store.Failed:
		return FileFailed
	case j.Status == store.Pending && j.WaitingOn == "":
		return FileNotSent
	}
	return FilePending
}

// ownKey names one of a file's own records in the job store: the file's reservation(s), its
// profile (not one embedded in a reservation or block file) or its block.
type ownKey struct{ entity, id string }

// settleInCloud: a file goes to Failed only when one of its own records is not in OPERA Cloud
// (phase 39b, user 2026-11-26; replaces point (1) of 37b for the steps). A Failed file whose own
// records all have their create done in the job store (created now or before, found, resolved by
// hand) had only a later step refused (routing, fixed charges, keywords, a block's grid, a share
// join, a check-in, a cancel, an update, an invalid newer export): it waits in Pending, the error
// stays in the problems and the next post sends that step again. A file with no own record (not
// readable, rates, packages, restrictions, stays) keeps its outcome.
func (f fileOutcomes) settleInCloud(ctx context.Context, st *store.Store, own map[string][]ownKey) {
	for file, o := range f {
		if o != FileFailed && o != FileFailedUpdate {
			continue
		}
		keys := own[file]
		if len(keys) == 0 {
			continue
		}
		inCloud := true
		for _, k := range keys {
			j, ok, err := st.Get(ctx, k.entity, k.id, store.StepCreate)
			if err != nil || !ok || j.Status != store.Done {
				inCloud = false
				break
			}
		}
		if inCloud {
			f[file] = FilePending
		}
	}
}

// limitFailed: a file the post took whose own records are not all in OPERA Cloud because a
// profile inside it was not created (a record limit: reservations use profiles posted from profile
// files, user 2026-11-07) goes to Failed, not left in the folder (user 2026-11-26: they were
// NotSent, so every post took them again). A file the limit did not reach stays NotSent; one whose
// own records are all in OPERA Cloud keeps its outcome (Pending or Success, phase 39b).
func (f fileOutcomes) limitFailed(ctx context.Context, st *store.Store, own map[string][]ownKey, skipped map[string]bool) {
	for file := range skipped {
		o, ok := f[file]
		if !ok || o == "" || o == FileNotSent || o == FileIgnore || o == FileUpdate {
			continue
		}
		keys := own[file]
		created := len(keys) > 0
		for _, k := range keys {
			j, found, err := st.Get(ctx, k.entity, k.id, store.StepCreate)
			if err != nil || !found || j.Status != store.Done {
				created = false
				break
			}
		}
		if !created {
			f[file] = FileFailed
		}
	}
}

// result gives each file its outcome; a file no job came from (the run stopped before it) is
// NotSent: it stays in the folder for the next post.
func (f fileOutcomes) result() map[string]string {
	out := map[string]string{}
	for file, o := range f {
		if o == "" {
			o = FileNotSent
		}
		out[file] = o
	}
	return out
}
