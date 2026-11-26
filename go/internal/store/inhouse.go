package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// In-house tracking (phase 37j) compares the V5 in-house extract with the job store and a
// read-back of the reservations OPERA Cloud has in house (getHotelReservations with
// searchType InHouse, GETs only). It is kept apart from the arrival-range read-back of
// reservation tracking: an in-house reservation arrived before the future extract starts, and
// each in-house Refresh replaces the whole list. Codes, dates and the room only: no guest.

// migrationV15 adds the in-house read-back. IF NOT EXISTS: a store set back to an older version
// keeps its tables.
const migrationV15 = `
CREATE TABLE IF NOT EXISTS inhouse_readback (
	dst_id            TEXT PRIMARY KEY,
	confirmation      TEXT NOT NULL DEFAULT '',
	pms_id            TEXT NOT NULL DEFAULT '',
	arrival           TEXT NOT NULL DEFAULT '',
	departure         TEXT NOT NULL DEFAULT '',
	room_type         TEXT NOT NULL DEFAULT '',
	room_type_charged TEXT NOT NULL DEFAULT '',
	rate_code         TEXT NOT NULL DEFAULT '',
	block_code        TEXT NOT NULL DEFAULT '',
	status            TEXT NOT NULL DEFAULT '',
	shared            INTEGER NOT NULL DEFAULT 0,
	room              TEXT NOT NULL DEFAULT '',
	read_at           TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS inhouse_read (
	id            INTEGER PRIMARY KEY CHECK (id = 1),
	read_at       TEXT NOT NULL,
	run           TEXT NOT NULL DEFAULT '',
	count         INTEGER NOT NULL DEFAULT 0,
	business_date TEXT NOT NULL DEFAULT ''
);`

// InHouseRead is the last in-house Refresh: when, its run, how many reservations OPERA Cloud
// had in house, and the hotel's business date then.
type InHouseRead struct {
	ReadAt       string `json:"readAt"`
	Run          string `json:"run,omitempty"`
	Count        int    `json:"count"`
	BusinessDate string `json:"businessDate,omitempty"`
}

// ReplaceInHouseReadback saves an in-house Refresh: the rows saved before are all replaced (a
// guest checked out since is no longer listed).
func (s *Store) ReplaceInHouseReadback(ctx context.Context, run, businessDate string, rows []Readback) error {
	if err := s.writable(); err != nil {
		return err
	}
	if s.version < 15 {
		return fmt.Errorf("job store schema version %d has no in-house read-back", s.version)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("in-house read-back: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM inhouse_readback`); err != nil {
		return fmt.Errorf("in-house read-back: %w", err)
	}
	at := now()
	for _, r := range rows {
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO inhouse_readback (dst_id, confirmation, pms_id, arrival, departure,
			room_type, room_type_charged, rate_code, block_code, status, shared, room, read_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.DstID, r.Confirmation, r.PMSID, r.Arrival, r.Departure, r.RoomType, r.RoomTypeCharged, r.RateCode,
			r.BlockCode, r.Status, r.Shared, r.Room, at)
		if err != nil {
			return fmt.Errorf("in-house read-back %s: %w", r.DstID, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO inhouse_read (id, read_at, run, count, business_date) VALUES (1,?,?,?,?)`,
		at, run, len(rows), businessDate); err != nil {
		return fmt.Errorf("in-house read-back: %w", err)
	}
	return tx.Commit()
}

// InHouseReadback returns the last in-house Refresh and its rows (by cloud ID); nil and no rows
// when there was none or the store is older than version 15.
func (s *Store) InHouseReadback(ctx context.Context) (*InHouseRead, []Readback, error) {
	if s.version < 15 {
		return nil, nil, nil
	}
	var r InHouseRead
	err := s.db.QueryRowContext(ctx, `SELECT read_at, run, count, business_date FROM inhouse_read WHERE id = 1`).
		Scan(&r.ReadAt, &r.Run, &r.Count, &r.BusinessDate)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("in-house read-back: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT dst_id, confirmation, pms_id, arrival, departure, room_type,
		room_type_charged, rate_code, block_code, status, shared, room, read_at FROM inhouse_readback ORDER BY dst_id`)
	if err != nil {
		return nil, nil, fmt.Errorf("in-house read-back: %w", err)
	}
	defer rows.Close()
	var out []Readback
	for rows.Next() {
		var b Readback
		if err := rows.Scan(&b.DstID, &b.Confirmation, &b.PMSID, &b.Arrival, &b.Departure, &b.RoomType,
			&b.RoomTypeCharged, &b.RateCode, &b.BlockCode, &b.Status, &b.Shared, &b.Room, &b.ReadAt); err != nil {
			return nil, nil, fmt.Errorf("in-house read-back: %w", err)
		}
		out = append(out, b)
	}
	return &r, out, rows.Err()
}
