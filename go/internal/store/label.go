package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Phase 59b (docs/update-consistency-review.md U1, L1; decisions.md 2026-12-06): the job store
// keeps the OXI label of the export each create and update sent, so an export older than the
// version in OPERA Cloud is never sent over it. Hashes alone cannot tell old from new: a file left
// in UPDATE or Failed and posted after a newer batch differs from the cloud version too.

// migrationV16 adds jobs.label: the OXI label of the export a create or an update sent (0 =
// unknown: a store from before 59b, a file without a label, or a step that is no version).
const migrationV16 = `ALTER TABLE jobs ADD COLUMN label INTEGER NOT NULL DEFAULT 0;`

// labelSet is added to a done move that records the label of the version just created.
const labelSet = ", label = ?"

// labelColumn reads the label where the schema has it; an older store opened read-only has none.
func (s *Store) labelColumn() string {
	if s.version >= 16 {
		return "label"
	}
	return "0"
}

// Label is the newest OXI label sent for a record: the highest of its create, update,
// reinstate (phase 59f) and block cancel (phase 59g) jobs, whatever their status. A refused or unanswered update of a newer
// export counts too: its file waits with the newer V5 data, and an older export sent meanwhile
// would stay in OPERA Cloud for as long as that update fails. 0 when no label is known.
func (s *Store) Label(ctx context.Context, entity, srcID string) (int64, error) {
	if s.version < 16 {
		return 0, nil
	}
	var n sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(label) FROM jobs WHERE entity = ? AND src_id = ? AND step IN (?, ?, ?, ?)`,
		entity, srcID, StepCreate, StepUpdate, StepReinstate, StepBlockCancel).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("label of %s %s: %w", entity, srcID, err)
	}
	return n.Int64, nil
}

// CancelLabel is the OXI label of the cancellation a record's done cancel job sent (phase 59f):
// 0 when the record has no done cancel job, or its cancel was sent before the label was kept.
// A cancel is a version of its own: an active export older than it is not sent over it, and
// one newer reinstates the reservation.
func (s *Store) CancelLabel(ctx context.Context, entity, srcID string) (int64, error) {
	j, ok, err := s.Get(ctx, entity, srcID, StepCancel)
	if err != nil || !ok || j.Status != Done {
		return 0, err
	}
	return j.Label, nil
}
