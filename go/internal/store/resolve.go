package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Records resolved by hand (phase 23c): a reservation, block or AR account the user created in
// OPERA Cloud themselves is told to the job store by `resolve apply`. Nothing is sent to OPERA
// Cloud; the create job is written done with the cloud ID and the mark "manual".

// migrationV8 adds the mark.
const migrationV8 = `ALTER TABLE jobs ADD COLUMN mark TEXT NOT NULL DEFAULT '';`

// MarkManual marks a job written done by `resolve apply`.
const MarkManual = "manual"

// MarkARList marks an EntityARAccount job of an account created from the hotel's list of AR
// accounts (Update OPERA Cloud, Create AR accounts, phase 22d): made by the tool, not by hand,
// so it is not counted with MarkManual.
const MarkARList = "arList"

// MarkMatched marks a profile create job done by matching a profile already in OPERA Cloud (by
// its V5 ID stamp or the identity match), not by creating it (phase 48): it gets add-only
// updates, so the shared data the hotel that created it wrote is kept.
const MarkMatched = "matched"

// SetMark sets the mark of a job that exists (schema version 8).
func (s *Store) SetMark(ctx context.Context, entity, srcID, step, mark string) error {
	if s.readOnly {
		return errors.New("job store is read-only")
	}
	if s.version < 8 {
		return fmt.Errorf("job store schema version %d has no mark", s.version)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET mark = ? WHERE entity = ? AND src_id = ? AND step = ?`, mark, entity, srcID, step)
	return err
}

// EntityARAccount: an AR account resolved by hand (phase 23c). SrcID = V5 AR number, Step =
// StepCreate, DstID = cloud account ID, and the confirmation column holds the cloud AR number,
// which may differ from the V5 one. The profile's AR step and the AR ledger read it first.
const EntityARAccount = "arAccount"

// markColumn reads the mark where the schema has it; an older store opened read-only has none.
func (s *Store) markColumn() string {
	if s.version >= 8 {
		return "mark"
	}
	return "''"
}

// Manual is one record to write done by hand: its create job, and the steps of the record that
// were made by hand with it (a block's grid and status).
type Manual struct {
	Entity, SrcID, DstID string
	Confirmation         string // cloud confirmation number (reservation) or AR number (arAccount)
	Steps                []ManualStep
}

// ManualStep is a step of the record written done with it; Insert adds the job when the store
// has none (the grid, which every post adds), else only an existing job is closed (the status,
// which exists only when the block needs a status change).
type ManualStep struct {
	Step   string
	Insert bool
}

// ResolveManual writes the records in one transaction: each create job done with its cloud ID,
// the mark manual and no version (file hash ""), so the next post adopts the export's version
// without sending anything (AdoptVersion). A job already done with another cloud ID refuses the
// whole write. Waiting steps of other records need no change: they look for the cloud ID on
// every post.
func (s *Store) ResolveManual(ctx context.Context, recs []Manual) error {
	if s.readOnly {
		return errors.New("job store is read-only")
	}
	if s.version < 8 {
		return fmt.Errorf("job store schema version %d has no mark", s.version)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := now()
	for _, r := range recs {
		if strings.TrimSpace(r.DstID) == "" {
			return fmt.Errorf("%s %s: no cloud ID", r.Entity, r.SrcID)
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO jobs (entity, src_id, step, status, dst_id, dst_confirmation, mark, updated_at, created_at)
			VALUES (?, ?, ?, 'done', ?, ?, ?, ?, ?)
			ON CONFLICT (entity, src_id, step) DO UPDATE SET
				status = 'done', dst_id = excluded.dst_id, dst_confirmation = excluded.dst_confirmation,
				mark = excluded.mark, file_hash = '', last_error = '', waiting_on = '', updated_at = excluded.updated_at
			WHERE jobs.status <> 'done' OR jobs.dst_id = excluded.dst_id`,
			r.Entity, r.SrcID, StepCreate, r.DstID, strings.TrimSpace(r.Confirmation), MarkManual, t, t)
		if err != nil {
			return fmt.Errorf("resolve %s %s: %w", r.Entity, r.SrcID, err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%s %s is already done in the job store with another cloud ID: nothing written", r.Entity, r.SrcID)
		}
		for _, st := range r.Steps {
			if st.Insert {
				_, err = tx.ExecContext(ctx, `
					INSERT INTO jobs (entity, src_id, step, status, dst_id, mark, updated_at, created_at)
					VALUES (?, ?, ?, 'done', ?, ?, ?, ?)
					ON CONFLICT (entity, src_id, step) DO UPDATE SET status = 'done', dst_id = excluded.dst_id,
						mark = excluded.mark, last_error = '', waiting_on = '', updated_at = excluded.updated_at
					WHERE jobs.status <> 'done'`,
					r.Entity, r.SrcID, st.Step, r.DstID, MarkManual, t, t)
			} else {
				_, err = tx.ExecContext(ctx, `UPDATE jobs SET status = 'done', dst_id = ?, mark = ?, last_error = '', waiting_on = '', updated_at = ?
					WHERE entity = ? AND src_id = ? AND step = ? AND status <> 'done'`,
					r.DstID, MarkManual, t, r.Entity, r.SrcID, st.Step)
			}
			if err != nil {
				return fmt.Errorf("resolve %s %s %s: %w", r.Entity, r.SrcID, st.Step, err)
			}
		}
	}
	return tx.Commit()
}

// AwaitsVersion: a create resolved by hand that no post has seen yet. It holds no version, so
// a dry run or a post must not take the export for a change (user, 2026-11-14).
func (j Job) AwaitsVersion() bool {
	return j.Mark == MarkManual && j.Status == Done && j.FileHash == ""
}

// AdoptVersion gives a create job resolved by hand the export's version (its first post after
// the apply): nothing is sent, and only an export that changes after this is an update (user,
// 2026-11-14). False when the job is not a manual one waiting for its version.
func (s *Store) AdoptVersion(ctx context.Context, j Job, hash string) (bool, error) {
	if !j.AwaitsVersion() || hash == "" {
		return false, nil
	}
	if s.readOnly {
		return false, errors.New("job store is read-only")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE jobs SET file_hash = ? WHERE entity = ? AND src_id = ? AND step = ?
		AND status = 'done' AND mark = ? AND file_hash = ''`, hash, j.Entity, j.SrcID, j.Step, MarkManual)
	if err != nil {
		return false, fmt.Errorf("adopt %s %s: %w", j.Entity, j.SrcID, err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// CreatesWithCloudID returns the V5 IDs whose create job is done with this cloud ID.
func (s *Store) CreatesWithCloudID(ctx context.Context, entity, dstID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT src_id FROM jobs WHERE entity = ? AND step = ? AND status = 'done' AND dst_id = ? ORDER BY src_id`,
		entity, StepCreate, dstID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ResolvedAR returns the AR account resolved by hand for a V5 AR number: the cloud AR number
// and account ID. ok is false when none is.
func (s *Store) ResolvedAR(ctx context.Context, v5No string) (cloudNo, accountID string, ok bool, err error) {
	if s == nil || s.version < 8 {
		return "", "", false, nil
	}
	err = s.db.QueryRowContext(ctx, `SELECT dst_confirmation, dst_id FROM jobs WHERE entity = ? AND src_id = ? AND step = ? AND status = 'done'`,
		EntityARAccount, v5No, StepCreate).Scan(&cloudNo, &accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return cloudNo, accountID, true, nil
}

// ARAccountResolved tells whether a cloud AR account is one told to the job store per V5 AR
// number (resolved by hand, 23c, or made from the hotel's list, 22d): such an account is never
// deleted when a profile's AR number changes (phase 59d).
func (s *Store) ARAccountResolved(ctx context.Context, accountID string) (bool, error) {
	if s == nil || s.version < 8 || accountID == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE entity = ? AND step = ? AND status = 'done' AND dst_id = ?`,
		EntityARAccount, StepCreate, accountID).Scan(&n)
	return n > 0, err
}
