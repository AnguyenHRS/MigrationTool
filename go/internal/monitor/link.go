package monitor

import (
	"oxi2ohip/internal/store"
)

// linker pairs V5 reservations with the job store and the saved read-back, the same way for
// reservation tracking (20f) and the availability balance (20g2): by the read-back's PMS ID
// first, else through the job store's cloud ID.
type linker struct {
	creates, shares  map[string]store.Job // by V5 ID
	byDst            map[string]string    // cloud ID → V5 ID
	rbByDst, rbByPMS map[string]store.Readback
}

func newLinker(jobs []store.Job, readback []store.Readback) *linker {
	l := &linker{creates: map[string]store.Job{}, shares: map[string]store.Job{}, byDst: map[string]string{},
		rbByDst: map[string]store.Readback{}, rbByPMS: map[string]store.Readback{}}
	for _, j := range jobs {
		if j.Entity != store.EntityReservation {
			continue
		}
		switch j.Step {
		case store.StepCreate:
			l.creates[j.SrcID] = j
			if j.DstID != "" {
				l.byDst[j.DstID] = j.SrcID
			}
		case store.StepCombineShare:
			l.shares[j.SrcID] = j
		}
	}
	for _, r := range readback {
		l.rbByDst[r.DstID] = r
		if r.PMSID != "" {
			l.rbByPMS[r.PMSID] = r
		}
	}
	return l
}

// find returns the create job and the read-back of a V5 reservation.
func (l *linker) find(id string) (job store.Job, hasJob bool, rb store.Readback, hasRB bool) {
	job, hasJob = l.creates[id]
	rb, hasRB = l.rbByPMS[id]
	if !hasRB && hasJob && job.DstID != "" {
		rb, hasRB = l.rbByDst[job.DstID]
	}
	return
}

// source is the V5 ID behind a read-back reservation ("" when none is known).
func (l *linker) source(rb store.Readback) string {
	if src := l.byDst[rb.DstID]; src != "" {
		return src
	}
	return rb.PMSID
}
