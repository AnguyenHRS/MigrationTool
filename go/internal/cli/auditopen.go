package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"oxi2ohip/internal/audit"
	"oxi2ohip/internal/store"
)

// auditOff leaves audit.db closed: only the throughput test sets it, to compare a post with and
// without the audit copy. Users have no switch (phase 33: always on).
var auditOff bool

// auditOptions tune the writer; tests shorten the flush or make the inserts fail.
var auditOptions = audit.WriterOptions{}

// openAudit starts the audit copy of a live post, utility post or update post (phase 33b):
// runs/audit.db beside the job store, the run with the mapping folder's hash, and a writer that
// calls hands every accepted write to. It runs after StartPostRun, so the store has its ID.
// Opening fails softly: a warning, the post goes on and keeps no bodies. The returned close
// detaches the writer from calls, drains it and closes the file; the caller defers it, so the
// end of a run, Stop and an error all keep what was queued.
func openAudit(ctx context.Context, st *store.Store, storePath string, calls *callLog, run, mappingDir string, stderr io.Writer) func() {
	if auditOff {
		return func() {}
	}
	warn := func(err error) {
		fmt.Fprintln(stderr, "warning: audit: request bodies are not kept for this run:", err)
	}
	id, err := st.ID(ctx)
	if err != nil {
		warn(err)
		return func() {}
	}
	db, notice, err := audit.Open(filepath.Join(filepath.Dir(storePath), audit.FileName), id, audit.SyncFull)
	if err != nil {
		warn(err)
		return func() {}
	}
	if notice != "" {
		fmt.Fprintln(stderr, "warning:", notice)
	}
	if err := db.StartRun(ctx, run, audit.HashDir(mappingDir)); err != nil {
		db.Close()
		warn(err)
		return func() {}
	}
	opt := auditOptions
	opt.Secrets = st.Secrets
	opt.Warn = func(s string) { fmt.Fprintln(stderr, "warning:", s) }
	w := audit.NewWriter(db, opt)
	calls.setAudit(w)
	return func() {
		calls.setAudit(nil) // waits for the bodies being queued
		if err := w.Close(); err != nil && w.Failed() == 0 {
			fmt.Fprintln(stderr, "warning: audit:", err)
		}
		if err := db.Close(); err != nil {
			fmt.Fprintln(stderr, "warning: audit:", err)
		}
	}
}
