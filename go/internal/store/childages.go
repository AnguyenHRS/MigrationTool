package store

import (
	"context"
	"errors"
)

// Child ages adjusted or assumed (phase 26b, docs/child-ages.md rule 5): the notes of the version
// of each reservation that is in OPERA Cloud, kept with its jobs so Step 6 Verify lists them
// after any later post. A re-post skips a done reservation without transforming it, so the notes
// of the run that created it would otherwise be lost. Ages only, never card data.

// migrationV9 adds the notes.
const migrationV9 = `
CREATE TABLE child_age_notes (
	src_id     TEXT NOT NULL,
	seq        INTEGER NOT NULL,
	file       TEXT NOT NULL DEFAULT '',
	note       TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (src_id, seq)
);`

// ChildAgeNote is one child age adjusted or assumed for a reservation.
type ChildAgeNote struct {
	SrcID, File, Note string
}

// SetChildAgeNotes replaces the notes of a reservation with those of the version just sent to
// OPERA Cloud; none removes them (an age corrected in V5 drops off the list).
func (s *Store) SetChildAgeNotes(ctx context.Context, srcID, file string, notes []string) error {
	if s.readOnly {
		return errors.New("job store is read-only")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM child_age_notes WHERE src_id = ?`, srcID); err != nil {
		return err
	}
	t := now()
	for i, n := range notes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO child_age_notes (src_id, seq, file, note, updated_at) VALUES (?, ?, ?, ?, ?)`,
			srcID, i, file, n, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ChildAgeNotes lists every reservation's notes, by V5 ID. An older store opened read-only has
// none.
func (s *Store) ChildAgeNotes(ctx context.Context) ([]ChildAgeNote, error) {
	out := []ChildAgeNote{}
	if s.version < 9 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT src_id, file, note FROM child_age_notes ORDER BY src_id, seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n ChildAgeNote
		if err := rows.Scan(&n.SrcID, &n.File, &n.Note); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
