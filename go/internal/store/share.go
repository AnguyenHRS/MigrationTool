package store

import (
	"context"
	"errors"
	"strings"
)

// Share legs (phase 18a, decisions.md 2026-11-17): the V5 share partners of each reservation, as
// the version in OPERA Cloud names them, kept whatever the combineShares setting is. The old
// tool marks every leg of a V5 share (IsShared), the leg that carries a rate amount
// (HasRateAmountShare) and one CombineShares row per leg and partner; the Reservation view and
// store export-legacy do the same from this table. Whether a share is combined still comes from
// the combineShare jobs.

// migrationV10 adds the table, filled from the combine jobs of the shares combined so far.
const migrationV10 = `
CREATE TABLE share_legs (
	src_id     TEXT PRIMARY KEY,
	partners   TEXT NOT NULL,
	rated      INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL
);
INSERT OR IGNORE INTO share_legs (src_id, partners, rated, updated_at) ` + shareLegsFromJobs + `;
DROP VIEW Reservation;
` + reservationView

// shareLegsFromJobs derives share legs from the done combineShare jobs, for a store that has
// none recorded (a store of version 9 or older): the job is the joining leg's, its dst_id the
// main leg's cloud ID. A joining leg's partners are the main leg and the other legs joined to
// it (phase 18j); the main leg's are the joining legs. The main leg is taken as the rated one,
// as under Entire (an unrated HOUSE main leg is corrected by its next post).
const shareLegsFromJobs = `
SELECT m.src_id AS src_id, group_concat(s.src_id, ',') AS partners, 1 AS rated, MAX(s.updated_at) AS updated_at
	FROM jobs s JOIN jobs m ON m.entity = 'reservation' AND m.step = 'create' AND m.status = 'done' AND m.dst_id = s.dst_id
	WHERE s.entity = 'reservation' AND s.step = 'combineShare' AND s.status = 'done' AND s.dst_id <> ''
	GROUP BY m.src_id
UNION ALL
SELECT s.src_id, m.src_id || COALESCE((SELECT ',' || group_concat(o.src_id, ',') FROM jobs o
		WHERE o.entity = 'reservation' AND o.step = 'combineShare' AND o.status = 'done'
		AND o.dst_id = s.dst_id AND o.src_id <> s.src_id), ''), 0, s.updated_at
	FROM jobs s JOIN jobs m ON m.entity = 'reservation' AND m.step = 'create' AND m.status = 'done' AND m.dst_id = s.dst_id
	WHERE s.entity = 'reservation' AND s.step = 'combineShare' AND s.status = 'done' AND s.dst_id <> ''
	GROUP BY s.src_id`

// SetShareLeg records the V5 share partners of a reservation and whether it carries a rate
// amount, from the version just posted; no partners removes the record (V5 has no share any
// more).
func (s *Store) SetShareLeg(ctx context.Context, srcID string, partners []string, rated bool) error {
	if s.readOnly {
		return errors.New("job store is read-only")
	}
	if len(partners) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM share_legs WHERE src_id = ?`, srcID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO share_legs (src_id, partners, rated, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (src_id) DO UPDATE SET partners = excluded.partners, rated = excluded.rated, updated_at = excluded.updated_at`,
		srcID, strings.Join(partners, ","), rated, now())
	return err
}

// ShareLegs returns the V5 share partners of every reservation that has some, by V5 ID. A
// read-only store older than version 10 gives those of its combined shares.
func (s *Store) ShareLegs(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, s.withShareLegs()+`SELECT src_id, partners FROM share_legs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var src, partners string
		if err := rows.Scan(&src, &partners); err != nil {
			return nil, err
		}
		out[src] = strings.Split(partners, ",")
	}
	return out, rows.Err()
}

// withShareLegs is the WITH clause that stands in for the share_legs table in a store opened
// read-only at version 9 or older; "" when the table is there.
func (s *Store) withShareLegs() string {
	if s.version >= 10 {
		return ""
	}
	return `WITH share_legs AS (` + shareLegsFromJobs + `) `
}
