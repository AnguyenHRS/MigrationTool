package store

import (
	"context"
	"fmt"
)

// Availability monitoring (phase 20g1) compares the V5 availability report with OPERA Cloud's
// AvailableRooms per room type and night. Like the reservation read-back, OPERA Cloud is read
// only when the user asks (getInventoryStatistics, GETs only) and the answer is saved, so every
// other view is offline and the completion gate (20h) can tell how old the read is.

// migrationV6 adds the availability read-back.
const migrationV6 = `
CREATE TABLE availability_readback (
	night     TEXT NOT NULL,
	room_type TEXT NOT NULL,
	available INTEGER NOT NULL,
	read_at   TEXT NOT NULL,
	PRIMARY KEY (night, room_type)
);
CREATE TABLE availability_ranges (
	range_from    TEXT NOT NULL,
	range_to      TEXT NOT NULL,
	read_at       TEXT NOT NULL,
	run           TEXT NOT NULL DEFAULT '',
	business_date TEXT NOT NULL DEFAULT ''
);`

// migrationV7 adds what makes up AvailableRooms (phase 20g2). detail is 1 when the row was read
// with them; rows saved by 20g1 keep 0 and their figures are unknown until the next Refresh.
const migrationV7 = `
ALTER TABLE availability_readback ADD COLUMN detail INTEGER NOT NULL DEFAULT 0;
ALTER TABLE availability_readback ADD COLUMN physical INTEGER NOT NULL DEFAULT 0;
ALTER TABLE availability_readback ADD COLUMN out_of_order INTEGER NOT NULL DEFAULT 0;
ALTER TABLE availability_readback ADD COLUMN overbooking INTEGER NOT NULL DEFAULT 0;
ALTER TABLE availability_readback ADD COLUMN block_npu INTEGER NOT NULL DEFAULT 0;`

// CloudAvailability is OPERA Cloud's AvailableRooms (overbooking included) of one cloud room
// type on one night, as the last Refresh read it.
type CloudAvailability struct {
	Night     string `json:"night"`
	RoomType  string `json:"roomType"`
	Available int    `json:"available"`
	ReadAt    string `json:"readAt"`
	// Detail tells whether the figures below were read (phase 20g2; a 20g1 row has none).
	Detail      bool `json:"detail"`
	Physical    int  `json:"physical"`
	OutOfOrder  int  `json:"outOfOrder"`
	Overbooking int  `json:"overbooking"`
	BlockNPU    int  `json:"blockNpu"` // rooms of deducting blocks not picked up
}

// AvailabilityRange is one Refresh: the nights it read, when, and the hotel's business date then.
type AvailabilityRange struct {
	From         string `json:"from"`
	To           string `json:"to"`
	ReadAt       string `json:"readAt"`
	Run          string `json:"run,omitempty"`
	BusinessDate string `json:"businessDate,omitempty"`
}

// ReplaceAvailability saves a Refresh of the nights [from, to]: every room type's rows of those
// nights are replaced (a room type OPERA Cloud no longer returns is no longer listed there).
func (s *Store) ReplaceAvailability(ctx context.Context, from, to, run, businessDate string, rows []CloudAvailability) error {
	if err := s.writable(); err != nil {
		return err
	}
	if s.version < 6 {
		return fmt.Errorf("job store schema version %d has no availability read-back", s.version)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("availability read-back: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM availability_readback WHERE night >= ? AND night <= ?`, from, to); err != nil {
		return fmt.Errorf("availability read-back: %w", err)
	}
	at := now()
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO availability_readback (night, room_type, available, read_at,
			detail, physical, out_of_order, overbooking, block_npu) VALUES (?,?,?,?,?,?,?,?,?)`,
			r.Night, r.RoomType, r.Available, at, r.Detail, r.Physical, r.OutOfOrder, r.Overbooking, r.BlockNPU); err != nil {
			return fmt.Errorf("availability read-back %s %s: %w", r.RoomType, r.Night, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO availability_ranges (range_from, range_to, read_at, run, business_date)
		VALUES (?,?,?,?,?)`, from, to, at, run, businessDate); err != nil {
		return fmt.Errorf("availability read-back: %w", err)
	}
	return tx.Commit()
}

// CloudAvailabilities returns the saved availability by night then room type; none from an older store.
func (s *Store) CloudAvailabilities(ctx context.Context) ([]CloudAvailability, error) {
	if s.version < 6 {
		return nil, nil
	}
	cols := "night, room_type, available, read_at"
	if s.version >= 7 {
		cols += ", detail, physical, out_of_order, overbooking, block_npu"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM availability_readback ORDER BY night, room_type`)
	if err != nil {
		return nil, fmt.Errorf("availability read-back: %w", err)
	}
	defer rows.Close()
	var out []CloudAvailability
	for rows.Next() {
		var r CloudAvailability
		dest := []any{&r.Night, &r.RoomType, &r.Available, &r.ReadAt}
		if s.version >= 7 {
			dest = append(dest, &r.Detail, &r.Physical, &r.OutOfOrder, &r.Overbooking, &r.BlockNPU)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("availability read-back: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AvailabilityRanges returns every availability Refresh, oldest first; none from an older store.
func (s *Store) AvailabilityRanges(ctx context.Context) ([]AvailabilityRange, error) {
	if s.version < 6 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT range_from, range_to, read_at, run, business_date FROM availability_ranges ORDER BY read_at, rowid`)
	if err != nil {
		return nil, fmt.Errorf("availability read-back: %w", err)
	}
	defer rows.Close()
	var out []AvailabilityRange
	for rows.Next() {
		var r AvailabilityRange
		if err := rows.Scan(&r.From, &r.To, &r.ReadAt, &r.Run, &r.BusinessDate); err != nil {
			return nil, fmt.Errorf("availability read-back: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
