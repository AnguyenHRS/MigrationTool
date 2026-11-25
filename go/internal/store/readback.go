package store

import (
	"context"
	"fmt"
	"strings"
)

// Reservation tracking (phase 20f) compares the V5 future reservations extract with the job
// store and a saved read-back of OPERA Cloud. The read-back is refreshed only when the user asks
// (getHotelReservations by arrival range, GETs only); every other view of the monitor is
// offline. Rows hold codes and dates only: no guest names (the shared guests are counted).

// migrationV5 adds the read-back tables.
const migrationV5 = `
CREATE TABLE readback (
	dst_id            TEXT PRIMARY KEY,
	confirmation      TEXT NOT NULL DEFAULT '',
	pms_id            TEXT NOT NULL DEFAULT '',
	arrival           TEXT NOT NULL,
	departure         TEXT NOT NULL DEFAULT '',
	room_type         TEXT NOT NULL DEFAULT '',
	room_type_charged TEXT NOT NULL DEFAULT '',
	rate_code         TEXT NOT NULL DEFAULT '',
	block_code        TEXT NOT NULL DEFAULT '',
	status            TEXT NOT NULL DEFAULT '',
	shared            INTEGER NOT NULL DEFAULT 0,
	read_at           TEXT NOT NULL
);
CREATE INDEX readback_pms ON readback (pms_id);
CREATE TABLE readback_ranges (
	range_from TEXT NOT NULL,
	range_to   TEXT NOT NULL,
	read_at    TEXT NOT NULL,
	run        TEXT NOT NULL DEFAULT '',
	count      INTEGER NOT NULL DEFAULT 0
);`

// Readback is one OPERA Cloud reservation as the last Refresh read it.
type Readback struct {
	DstID           string `json:"dstId"`
	Confirmation    string `json:"confirmation,omitempty"`
	PMSID           string `json:"pmsId,omitempty"` // the V5 reservation ID, when the tool posted it
	Arrival         string `json:"arrival"`
	Departure       string `json:"departure"`
	RoomType        string `json:"roomType,omitempty"`
	RoomTypeCharged string `json:"roomTypeCharged,omitempty"`
	RateCode        string `json:"rateCode,omitempty"`
	BlockCode       string `json:"blockCode,omitempty"`
	Status          string `json:"status"`
	Shared          int    `json:"shared"`         // guests sharing the reservation (sharedGuests)
	Room            string `json:"room,omitempty"` // the room, kept by the in-house read-back only (37j)
	ReadAt          string `json:"readAt"`
}

// ReadbackRange is one Refresh: the arrival dates it read and when.
type ReadbackRange struct {
	From   string `json:"from"`
	To     string `json:"to"`
	ReadAt string `json:"readAt"`
	Run    string `json:"run,omitempty"`
	Count  int    `json:"count"`
}

// ReplaceReadback saves a Refresh of the arrival dates [from, to]: the rows saved before for
// those dates are replaced (a reservation gone from OPERA Cloud or moved out of the range is no
// longer listed there), rows outside the range stay.
func (s *Store) ReplaceReadback(ctx context.Context, from, to, run string, rows []Readback) error {
	if err := s.writable(); err != nil {
		return err
	}
	if s.version < 5 {
		return fmt.Errorf("job store schema version %d has no read-back", s.version)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("read-back: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM readback WHERE arrival >= ? AND arrival <= ?`, from, to); err != nil {
		return fmt.Errorf("read-back: %w", err)
	}
	at := now()
	for _, r := range rows {
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO readback (dst_id, confirmation, pms_id, arrival, departure,
			room_type, room_type_charged, rate_code, block_code, status, shared, read_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.DstID, r.Confirmation, r.PMSID, r.Arrival, r.Departure, r.RoomType, r.RoomTypeCharged, r.RateCode,
			r.BlockCode, r.Status, r.Shared, at)
		if err != nil {
			return fmt.Errorf("read-back %s: %w", r.DstID, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO readback_ranges (range_from, range_to, read_at, run, count) VALUES (?,?,?,?,?)`,
		from, to, at, run, len(rows)); err != nil {
		return fmt.Errorf("read-back: %w", err)
	}
	return tx.Commit()
}

// Readbacks returns the saved read-back, by arrival then cloud ID; none from an older store.
func (s *Store) Readbacks(ctx context.Context) ([]Readback, error) {
	if s.version < 5 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT dst_id, confirmation, pms_id, arrival, departure, room_type,
		room_type_charged, rate_code, block_code, status, shared, read_at FROM readback ORDER BY arrival, dst_id`)
	if err != nil {
		return nil, fmt.Errorf("read-back: %w", err)
	}
	defer rows.Close()
	var out []Readback
	for rows.Next() {
		var r Readback
		if err := rows.Scan(&r.DstID, &r.Confirmation, &r.PMSID, &r.Arrival, &r.Departure, &r.RoomType,
			&r.RoomTypeCharged, &r.RateCode, &r.BlockCode, &r.Status, &r.Shared, &r.ReadAt); err != nil {
			return nil, fmt.Errorf("read-back: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReadbackRanges returns every Refresh, oldest first; none from an older store.
func (s *Store) ReadbackRanges(ctx context.Context) ([]ReadbackRange, error) {
	if s.version < 5 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT range_from, range_to, read_at, run, count FROM readback_ranges ORDER BY read_at, rowid`)
	if err != nil {
		return nil, fmt.Errorf("read-back: %w", err)
	}
	defer rows.Close()
	var out []ReadbackRange
	for rows.Next() {
		var r ReadbackRange
		if err := rows.Scan(&r.From, &r.To, &r.ReadAt, &r.Run, &r.Count); err != nil {
			return nil, fmt.Errorf("read-back: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Covered tells whether a Refresh read the arrival date (YYYY-MM-DD).
func Covered(ranges []ReadbackRange, date string) bool {
	for _, r := range ranges {
		if strings.Compare(date, r.From) >= 0 && strings.Compare(date, r.To) <= 0 {
			return true
		}
	}
	return false
}
