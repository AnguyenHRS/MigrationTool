package orchestrator

import (
	"context"
	"time"

	"oxi2ohip/internal/store"
)

// File outcomes of a post, for sorting the export folder (decisions.md 2026-10-23): the desktop
// app moves each file into Success, Failed, Pending or Ignore under the folder.
const (
	FileSuccess = "Success" // every record of the file is in OPERA Cloud (created, matched, done before)
	FileFailed  = "Failed"  // a record of the file failed during the post
	FilePending = "Pending" // a record failed validation, waits or is unfinished; or the file was not read
	// FileIgnore: nothing in the file can be migrated any more (a package whose details all
	// ended before the business date, a reservation that departs by it; decisions.md
	// 2026-10-25), so it is set aside, never posted.
	FileIgnore = "Ignore"
	// FileUpdate: a record of the file is in OPERA Cloud already and its export changed, while
	// Update changed records is No (or the entity's update is not built): set aside into UPDATE
	// for a later batch (phase 19).
	FileUpdate = "Update"
)

// fileRank orders the outcomes: the worst of a file's records wins.
var fileRank = map[string]int{FileIgnore: 0, FileSuccess: 0, FileUpdate: 1, FilePending: 2, FileFailed: 3}

// fileOutcomes folds every job outcome of a run into its source file.
type fileOutcomes map[string]string

func newFileOutcomes(files []string) fileOutcomes {
	f := fileOutcomes{}
	for _, name := range files {
		f[name] = "" // no outcome yet: Pending at the end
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

// note records one job outcome: failed → Failed; invalid, waiting, unfinished, not sent → Pending; a
// past stay → Ignore; the rest (created, matched, skipped, nothing to do) → Success.
func (f fileOutcomes) note(file string, o outcome) {
	switch o {
	case outFailed:
		f.set(file, FileFailed)
	case outInvalid, outWaiting, outUnfinished, outNotSent:
		f.set(file, FilePending)
	case outPast, outIgnored:
		f.set(file, FileIgnore)
	case outChanged:
		f.set(file, FileUpdate)
	default:
		f.set(file, FileSuccess)
	}
}

// noteStep records the outcome of an extra step of a record that is in the cloud (AR account,
// keywords, preferences, negotiated rates, commission, relationships, routing, fixed charges):
// a failed step makes the file Pending, not Failed, since its own record was created
// (decisions.md 2026-11-06). Its error stays in the run's problems and the store retries it.
func (f fileOutcomes) noteStep(file string, o outcome) {
	if o == outFailed {
		f.set(file, FilePending)
		return
	}
	f.note(file, o)
}

// follow gives files superseded by file its outcome: Success or Ignore once it is settled, else
// Pending (decisions.md 2026-10-25 for rates; phase 18e for reservations).
func (f fileOutcomes) follow(file string, superseded []string) {
	o := f[file]
	for _, s := range superseded {
		switch o {
		case FileSuccess, FileIgnore, FileUpdate:
			f.set(s, o)
		default:
			f.set(s, FilePending)
		}
	}
}

// notePostPhases adds the steps run after the reservations. Block link and cancel come from
// the store, where each job ended: done → Success, anything else → Pending. A failed block
// link is an extra step of a reservation that was created (decisions.md 2026-11-06); a failed
// cancel is the file's own action and stays Failed. Room routing, share join and check-in come
// from the steps the run's reservations need (phase 21a): a needed step whose job is not done
// (waiting, failed, unfinished, not started, or missing) makes each of its files Pending. A
// job of a step the record no longer needs holds no file.
func (f fileOutcomes) notePostPhases(ctx context.Context, st *store.Store, needed []neededStep) {
	for _, n := range needed {
		if done, err := isStepDone(ctx, st, n.rid, n.step); err == nil && done {
			continue
		}
		for _, file := range n.files {
			f.set(file, FilePending)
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
		switch j.Status {
		case store.Done:
			f.set(j.File, FileSuccess)
		case store.Failed:
			if j.Step == store.StepCancel {
				f.set(j.File, FileFailed)
			} else {
				f.set(j.File, FilePending)
			}
		default:
			f.set(j.File, FilePending)
		}
	}
}

// result gives each file its outcome; a file no job came from (not readable, ignored) is Pending.
func (f fileOutcomes) result() map[string]string {
	out := map[string]string{}
	for file, o := range f {
		if o == "" {
			o = FilePending
		}
		out[file] = o
	}
	return out
}
