package store

import (
	"context"
	"errors"
	"fmt"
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

// MarkShareBroken marks a done combineShare job whose share was broken in OPERA Cloud (phase
// 18k): the join it made is gone, so the job no longer counts as done (CompleteCombineShare,
// the combine post-phase, the dry run), yet it is not an open step either, as a pending job
// would be: a leg V5 no longer shares has nothing to join. When V5 shares the leg again, the
// combine post-phase opens the job and joins it again; Done clears the mark.
const MarkShareBroken = "shareBroken"

// migrationV11 makes the Reservation view leave out combine jobs marked MarkShareBroken.
var migrationV11 = `DROP VIEW Reservation;
CREATE VIEW Reservation AS ` + reservationSelectV11 + `;
`

// reservationSelectV11 is reservationSelect with a combine job marked MarkShareBroken not
// counted as done. The views of versions 2 to 10 keep the older text: the mark column only
// exists from version 8.
var reservationSelectV11 = strings.ReplaceAll(reservationSelect, "s.status = 'done'", "s.status = 'done' AND s.mark <> '"+MarkShareBroken+"'")

// MarkCombineBroken marks the done combineShare job of a reservation whose join with mainCloud
// was broken (MarkShareBroken); another main leg's job is left as it is. It tells whether a job
// was marked.
func (s *Store) MarkCombineBroken(ctx context.Context, srcID, mainCloud string) (bool, error) {
	if s.readOnly {
		return false, errors.New("job store is read-only")
	}
	r, err := s.db.ExecContext(ctx, `UPDATE jobs SET mark = ?, updated_at = ?
		WHERE entity = 'reservation' AND step = ? AND src_id = ? AND status = 'done' AND dst_id = ?`,
		MarkShareBroken, now(), StepCombineShare, srcID, mainCloud)
	if err != nil {
		return false, fmt.Errorf("mark share broken %s: %w", srcID, err)
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// JoinedTo returns the done combineShare jobs whose join is mainCloud (a combine's DstID is the
// partner joined, decisions.md 2026-12-04), by V5 ID; a join broken since (MarkShareBroken) is
// left out (phase 58b).
func (s *Store) JoinedTo(ctx context.Context, mainCloud string) ([]Job, error) {
	if mainCloud == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+s.jobColumns()+`
		FROM jobs WHERE entity = ? AND step = ? AND status = ? AND dst_id = ? ORDER BY src_id`,
		EntityReservation, StepCombineShare, Done, mainCloud)
	if err != nil {
		return nil, fmt.Errorf("joined to %s: %w", mainCloud, err)
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("joined to %s: %w", mainCloud, err)
		}
		if !j.ShareBroken() {
			out = append(out, j)
		}
	}
	return out, rows.Err()
}

// ShareBroken: a combineShare job done once, whose share was broken since (MarkShareBroken).
func (j Job) ShareBroken() bool { return j.Status == Done && j.Mark == MarkShareBroken }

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

// ShareLegRow is one reservation's share record: its V5 partners and whether it carries the
// rate amount (phase 37i, Share tracking).
type ShareLegRow struct {
	SrcID    string
	Partners []string
	Rated    bool
}

// ShareLegRows returns every share record by V5 ID. A read-only store older than version 10
// gives those of its combined shares, the main leg taken as the rated one.
func (s *Store) ShareLegRows(ctx context.Context) ([]ShareLegRow, error) {
	rows, err := s.db.QueryContext(ctx, s.withShareLegs()+`SELECT src_id, partners, rated FROM share_legs ORDER BY src_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShareLegRow
	for rows.Next() {
		var r ShareLegRow
		var partners string
		if err := rows.Scan(&r.SrcID, &partners, &r.Rated); err != nil {
			return nil, err
		}
		r.Partners = strings.Split(partners, ",")
		out = append(out, r)
	}
	return out, rows.Err()
}
