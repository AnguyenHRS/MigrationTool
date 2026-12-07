package store

import "context"

// MarkNotNeeded marks a block link job closed without a call (phase 59c): the newest export no
// longer puts the reservation in that block (another block, or none), or the reservation is
// Cancelled in OPERA Cloud. The job is done, so it is no open step and the link step never sends
// it; it is not a link that was made. A new block for the reservation opens the job again (Requeue)
// and clears the mark, as Reopen and Done do.
const MarkNotNeeded = "notNeeded"

// NotNeeded: a block link job closed without a call (MarkNotNeeded).
func (j Job) NotNeeded() bool { return j.Status == Done && j.Mark == MarkNotNeeded }

// DoneNotNeeded closes an inflight job as not needed (inflight -> done with MarkNotNeeded),
// through the result journal like any done result. dstID is the cloud reservation ID.
func (s *Store) DoneNotNeeded(ctx context.Context, j Job, dstID string) (Job, error) {
	return s.doneWith(ctx, j, dstID, nil, MarkNotNeeded)
}
