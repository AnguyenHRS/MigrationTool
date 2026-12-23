// Package store is the probe's SQLite database (probe.db): the OXI messages received (card
// numbers masked), the newest message of each V5 record, the Oracle extract runs and the sync
// gaps. The probe is the only writer; the migration tool may later open it read-only (WAL mode
// lets it read while messages keep arriving).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS oxi_message (
	id             INTEGER PRIMARY KEY,
	received_at    TEXT NOT NULL,
	source         TEXT NOT NULL,          -- http or folder
	source_ref     TEXT NOT NULL DEFAULT '', -- client address or file path
	property       TEXT NOT NULL DEFAULT '',
	message_type   TEXT NOT NULL DEFAULT '',  -- OXI messageType (RESERVATION, PROFILE, ALLOTMENT, ...)
	transaction_id INTEGER NOT NULL DEFAULT 0,
	label_status   TEXT NOT NULL DEFAULT '',  -- NEW, SUCCESS, FAILED, DELETE
	kind           TEXT NOT NULL DEFAULT '',  -- parser kind: reservation, profile, block, ...
	action         TEXT NOT NULL DEFAULT '',  -- mfReservationAction or block notification type
	v5_id          TEXT NOT NULL DEFAULT '',  -- reservationID (CONFIRMATION_NO), block code, profile id
	body_hash      TEXT NOT NULL,             -- sha256 of the masked body
	xml_masked     BLOB NOT NULL,
	parse_error    TEXT NOT NULL DEFAULT '',
	repeats        INTEGER NOT NULL DEFAULT 0, -- same message received again (OXI resends)
	UNIQUE (property, transaction_id, body_hash)
);
CREATE INDEX IF NOT EXISTS oxi_message_record ON oxi_message (kind, v5_id);

CREATE TABLE IF NOT EXISTS oxi_latest (
	kind           TEXT NOT NULL,
	v5_id          TEXT NOT NULL,
	message_id     INTEGER NOT NULL,
	transaction_id INTEGER NOT NULL,
	status         TEXT NOT NULL DEFAULT '', -- reservation status type, or block status type
	arrival        TEXT NOT NULL DEFAULT '', -- YYYY-MM-DD (block: start date)
	departure      TEXT NOT NULL DEFAULT '', -- YYYY-MM-DD (block: end date)
	room_type      TEXT NOT NULL DEFAULT '',
	rate_code      TEXT NOT NULL DEFAULT '',
	block_code     TEXT NOT NULL DEFAULT '',
	share_code     TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (kind, v5_id)
);

CREATE TABLE IF NOT EXISTS watched_file (
	path       TEXT PRIMARY KEY,
	size       INTEGER NOT NULL,
	mod_time   TEXT NOT NULL,
	message_id INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS extract_run (
	id            INTEGER PRIMARY KEY,
	started_at    TEXT NOT NULL,
	finished_at   TEXT NOT NULL DEFAULT '',
	resort        TEXT NOT NULL,
	business_date TEXT NOT NULL,
	kind          TEXT NOT NULL, -- future, inhouse, block
	row_count     INTEGER NOT NULL DEFAULT 0,
	csv_path      TEXT NOT NULL DEFAULT '',
	error         TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS extract_reservation (
	run_id           INTEGER NOT NULL REFERENCES extract_run(id),
	confirmation_no  TEXT NOT NULL,
	resv_name_id     TEXT NOT NULL DEFAULT '',
	resv_status      TEXT NOT NULL DEFAULT '',
	arrival          TEXT NOT NULL DEFAULT '',
	departure        TEXT NOT NULL DEFAULT '',
	rate_code        TEXT NOT NULL DEFAULT '',
	block_code       TEXT NOT NULL DEFAULT '',
	room_type        TEXT NOT NULL DEFAULT '',
	booked_room_type TEXT NOT NULL DEFAULT '',
	room             TEXT NOT NULL DEFAULT '',
	share_id         TEXT NOT NULL DEFAULT '',
	shared_yn        TEXT NOT NULL DEFAULT '',
	adults           TEXT NOT NULL DEFAULT '',
	children         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS extract_reservation_run ON extract_reservation (run_id);

CREATE TABLE IF NOT EXISTS extract_block_night (
	run_id         INTEGER NOT NULL REFERENCES extract_run(id),
	allotment_code TEXT NOT NULL,
	room_category  TEXT NOT NULL DEFAULT '',
	allotment_date TEXT NOT NULL DEFAULT '',
	to_sell        TEXT NOT NULL DEFAULT '',
	sold           TEXT NOT NULL DEFAULT '',
	row_json       TEXT NOT NULL DEFAULT '{}' -- every allowed column of the row
);
CREATE INDEX IF NOT EXISTS extract_block_night_run ON extract_block_night (run_id);

CREATE TABLE IF NOT EXISTS check_run (
	id            INTEGER PRIMARY KEY,
	at            TEXT NOT NULL,
	business_date TEXT NOT NULL DEFAULT '',
	runs          TEXT NOT NULL DEFAULT '', -- extract run ids compared
	gaps          INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS sync_gap (
	check_id  INTEGER NOT NULL REFERENCES check_run(id),
	kind      TEXT NOT NULL,  -- reservation or block
	v5_id     TEXT NOT NULL,
	gap       TEXT NOT NULL,  -- missing_in_oxi, differs, not_in_extract, grid_differs
	field     TEXT NOT NULL DEFAULT '',
	xml_value TEXT NOT NULL DEFAULT '',
	db_value  TEXT NOT NULL DEFAULT '',
	reason    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS sync_gap_check ON sync_gap (check_id);
`

// DB is an open probe.db.
type DB struct {
	*sql.DB
	path string
}

// Open opens (and creates) probe.db in WAL mode.
func Open(path string) (*DB, error) {
	if path == "" {
		return nil, errors.New("no probe.db path")
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One writer: SQLite serialises writes anyway, and one connection avoids SQLITE_BUSY between
	// the listener and the watcher.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: create schema: %w", path, err)
	}
	return &DB{DB: db, path: path}, nil
}

// Path is the file the store was opened from.
func (d *DB) Path() string { return d.path }

// Now is the time format stored in every *_at column (UTC, RFC 3339).
func Now() string { return time.Now().UTC().Format(time.RFC3339) }

// Message is one OXI message to store. XMLMasked must already be masked.
type Message struct {
	Source, SourceRef                      string
	Property, MessageType, LabelStatus     string
	TransactionID                          int64
	Kind, Action, V5ID, BodyHash, ParseErr string
	XMLMasked                              []byte
	// Records are the V5 records this message is the newest full message of: usually one, more
	// for an in-house share message (each embedded sharer is a reservation of its own). Empty
	// when the message did not parse or is not a full message (a SHARE action message).
	Records []Record
}

// Record is the summary of a V5 record kept from its newest message.
type Record struct {
	Kind, V5ID                                                           string
	Status, Arrival, Departure, RoomType, RateCode, BlockCode, ShareCode string
}

// AddMessage stores a message in one transaction: the message row, then the record's newest
// message when this one is newer (higher transactionId, then later arrival). A repeat of a
// message already stored (same property, transactionId and body) only counts the repeat; dup
// tells the caller.
func (d *DB) AddMessage(ctx context.Context, m Message) (id int64, dup bool, err error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT id FROM oxi_message WHERE property = ? AND transaction_id = ? AND body_hash = ?`,
		m.Property, m.TransactionID, m.BodyHash).Scan(&id)
	switch {
	case err == nil:
		if _, err := tx.ExecContext(ctx, `UPDATE oxi_message SET repeats = repeats + 1 WHERE id = ?`, id); err != nil {
			return 0, false, err
		}
		return id, true, tx.Commit()
	case !errors.Is(err, sql.ErrNoRows):
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO oxi_message (received_at, source, source_ref, property, message_type,
		transaction_id, label_status, kind, action, v5_id, body_hash, xml_masked, parse_error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		Now(), m.Source, m.SourceRef, m.Property, m.MessageType, m.TransactionID, m.LabelStatus, m.Kind, m.Action,
		m.V5ID, m.BodyHash, m.XMLMasked, m.ParseErr)
	if err != nil {
		return 0, false, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, false, err
	}
	for _, l := range m.Records {
		// The newest message wins by transactionId (OXI numbers them in order), then by arrival.
		_, err = tx.ExecContext(ctx, `INSERT INTO oxi_latest (kind, v5_id, message_id, transaction_id, status, arrival,
			departure, room_type, rate_code, block_code, share_code) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (kind, v5_id) DO UPDATE SET message_id = excluded.message_id,
				transaction_id = excluded.transaction_id, status = excluded.status, arrival = excluded.arrival,
				departure = excluded.departure, room_type = excluded.room_type, rate_code = excluded.rate_code,
				block_code = excluded.block_code, share_code = excluded.share_code
			WHERE excluded.transaction_id >= oxi_latest.transaction_id`,
			l.Kind, l.V5ID, id, m.TransactionID, l.Status, l.Arrival, l.Departure, l.RoomType, l.RateCode, l.BlockCode, l.ShareCode)
		if err != nil {
			return 0, false, err
		}
	}
	return id, false, tx.Commit()
}

// Watched tells whether a file of the export folder was already read with this size and time.
func (d *DB) Watched(ctx context.Context, path string, size int64, mod time.Time) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM watched_file WHERE path = ? AND size = ? AND mod_time = ?`,
		path, size, mod.UTC().Format(time.RFC3339Nano)).Scan(&n)
	return n > 0, err
}

// MarkWatched records a file of the export folder as read.
func (d *DB) MarkWatched(ctx context.Context, path string, size int64, mod time.Time, messageID int64) error {
	_, err := d.ExecContext(ctx, `INSERT INTO watched_file (path, size, mod_time, message_id) VALUES (?, ?, ?, ?)
		ON CONFLICT (path) DO UPDATE SET size = excluded.size, mod_time = excluded.mod_time, message_id = excluded.message_id`,
		path, size, mod.UTC().Format(time.RFC3339Nano), messageID)
	return err
}
