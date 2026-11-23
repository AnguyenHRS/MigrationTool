// Package audit keeps the body of every request OPERA Cloud accepted, for a later audit
// (phase 33). The bodies live in their own SQLite file, runs/audit.db beside the job store:
// the job store stays small and fast (the legacy tool kept bodies with its state and slowed
// down at a few hundred thousand records), and audit.db is never part of the store's backup or
// quick_check before a post (phase 32e). Nothing in the tool reads audit.db to decide what to
// send; the job store stays the only source of truth.
//
// A body is stored as the tool built it: card placeholders ({{token:...}}, {{card:...}}) are
// kept, and Scrub removes any token or card-like number that would still be in it.
package audit

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	_ "modernc.org/sqlite"
)

// FileName is audit.db's name beside the job store.
const FileName = "audit.db"

const schemaVersion = 1

const schema = `
CREATE TABLE meta (
	store_id TEXT NOT NULL,
	created  TEXT NOT NULL
);
CREATE TABLE runs (
	run          TEXT PRIMARY KEY,
	mapping_hash TEXT NOT NULL DEFAULT '',
	started      TEXT NOT NULL,
	incomplete   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE sent (
	seq         INTEGER PRIMARY KEY,
	call_id     TEXT NOT NULL DEFAULT '',
	run         TEXT NOT NULL,
	entity      TEXT NOT NULL,
	src_id      TEXT NOT NULL,
	step        TEXT NOT NULL,
	operation   TEXT NOT NULL DEFAULT '',
	method      TEXT NOT NULL,
	path        TEXT NOT NULL,
	http_status INTEGER NOT NULL,
	dst_id      TEXT NOT NULL DEFAULT '',
	body_hash   TEXT NOT NULL,
	sent_at     TEXT NOT NULL,
	body        BLOB NOT NULL
);
CREATE INDEX sent_record ON sent (entity, src_id);
CREATE INDEX sent_run ON sent (run);`

// Sync is the SQLite synchronous level of audit.db.
type Sync string

const (
	SyncFull   Sync = "FULL"   // every commit reaches the disk (the job store's level)
	SyncNormal Sync = "NORMAL" // WAL: a power cut may lose the last commits, never corrupts
)

// DB is an open audit.db.
type DB struct {
	db   *sql.DB
	path string
}

// Open opens or creates audit.db at path for the job store storeID. A file that belongs to
// another store is set aside as <path>.aside-<time> and a new one is started; the returned
// warning says so (empty otherwise).
func Open(path, storeID string, sync Sync) (*DB, string, error) {
	if storeID == "" {
		return nil, "", errors.New("audit: the job store has no ID yet")
	}
	if sync == "" {
		sync = SyncFull
	}
	var warning string
	if _, err := os.Stat(path); err == nil {
		owner, err := storeOf(path)
		if err != nil || owner != storeID {
			aside := path + ".aside-" + time.Now().Format("20060102-150405")
			if err := setAside(path, aside); err != nil {
				return nil, "", fmt.Errorf("audit: %s belongs to another job store and could not be set aside: %w", path, err)
			}
			if err != nil {
				warning = fmt.Sprintf("audit: %s could not be read; set aside as %s, a new one is started", path, filepath.Base(aside))
			} else {
				warning = fmt.Sprintf("audit: %s belongs to another job store; set aside as %s, a new one is started", path, filepath.Base(aside))
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, "", fmt.Errorf("audit: %w", err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous("+string(sync)+")")
	if err != nil {
		return nil, "", fmt.Errorf("audit: %w", err)
	}
	// One connection: one writer goroutine, and the reads of the audit report.
	db.SetMaxOpenConns(1)
	a := &DB{db: db, path: path}
	if err := a.migrate(storeID); err != nil {
		db.Close()
		return nil, "", err
	}
	return a, warning, nil
}

// OpenReadOnly opens an existing audit.db for the report; os.ErrNotExist when there is none.
func OpenReadOnly(path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	db.SetMaxOpenConns(1)
	return &DB{db: db, path: path}, nil
}

// storeOf reads the store ID an existing audit.db belongs to.
func storeOf(path string) (string, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	var id string
	err = db.QueryRow(`SELECT store_id FROM meta LIMIT 1`).Scan(&id)
	return id, err
}

// setAside renames the file and its WAL sidecars, all or nothing.
func setAside(path, aside string) error {
	var moved [][2]string
	for _, suffix := range []string{"", "-wal", "-shm"} {
		from := path + suffix
		if _, err := os.Stat(from); err != nil {
			continue
		}
		if err := os.Rename(from, aside+suffix); err != nil {
			for _, m := range moved {
				os.Rename(m[1], m[0])
			}
			return err
		}
		moved = append(moved, [2]string{from, aside + suffix})
	}
	return nil
}

func (a *DB) migrate(storeID string) error {
	var v int
	if err := a.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	switch {
	case v == schemaVersion:
		return nil
	case v > schemaVersion:
		return fmt.Errorf("audit: %s has schema version %d, newer than this tool (%d)", a.path, v, schemaVersion)
	case v != 0:
		return fmt.Errorf("audit: %s has unknown schema version %d", a.path, v)
	}
	tx, err := a.db.Begin()
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema); err != nil {
		return fmt.Errorf("audit schema: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO meta (store_id, created) VALUES (?, ?)`, storeID, now()); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return tx.Commit()
}

// Close checkpoints the WAL into the file and closes it.
func (a *DB) Close() error {
	a.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return a.db.Close()
}

// Path is the file's path.
func (a *DB) Path() string { return a.path }

// StartRun records a run and the hash of the mapping folder its bodies were built with.
func (a *DB) StartRun(ctx context.Context, run, mappingHash string) error {
	_, err := a.db.ExecContext(ctx, `INSERT INTO runs (run, mapping_hash, started) VALUES (?, ?, ?)
		ON CONFLICT (run) DO UPDATE SET mapping_hash = excluded.mapping_hash`, run, mappingHash, now())
	return err
}

// MarkIncomplete notes that a run's bodies are not all kept (an audit write failed).
func (a *DB) MarkIncomplete(ctx context.Context, run string) error {
	_, err := a.db.ExecContext(ctx, `INSERT INTO runs (run, started, incomplete) VALUES (?, ?, 1)
		ON CONFLICT (run) DO UPDATE SET incomplete = 1`, run, now())
	return err
}

// Entry is one accepted request.
type Entry struct {
	CallID     string // HttpRequest.Id of the call in the job store
	Run        string
	Entity     string
	SrcID      string
	Step       string
	Operation  string
	Method     string
	Path       string
	HTTPStatus int
	DstID      string
	SentAt     time.Time
	Body       []byte // the body as built (placeholders kept); scrubbed before it is stored
}

// Row is a stored entry, as the report reads it.
type Row struct {
	Seq         int64
	CallID      string
	Run         string
	Entity      string
	SrcID       string
	Step        string
	Operation   string
	Method      string
	Path        string
	HTTPStatus  int
	DstID       string
	BodyHash    string
	SentAt      string
	MappingHash string
	Body        []byte // uncompressed
}

// BodyHash is the hash a stored body is known by (sha256 of the scrubbed body).
func BodyHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func compress(body []byte) []byte {
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.DefaultCompression)
	w.Write(body)
	w.Close()
	return b.Bytes()
}

func decompress(blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, nil
	}
	r, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// insert stores prepared rows in one transaction.
func (a *DB) insert(ctx context.Context, rows []prepared) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO sent (call_id, run, entity, src_id, step, operation,
		method, path, http_status, dst_id, body_hash, sent_at, body) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		e := r.entry
		if _, err := stmt.ExecContext(ctx, e.CallID, e.Run, e.Entity, e.SrcID, e.Step, e.Operation,
			e.Method, e.Path, e.HTTPStatus, e.DstID, r.hash, e.SentAt.UTC().Format(time.RFC3339Nano), r.blob); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Filter selects rows for the report; empty fields select everything.
type Filter struct {
	Run    string
	Entity string
	SrcID  string // exact V5 ID
	// Record matches a V5 ID or an ID that starts with "<ID>|": an update-post job keys its
	// record as "49463|<hash>" (phase 33c, user 2026-11-23).
	Record string
}

// RecordRange is the half-open text range of the IDs "<id>|...": '}' follows '|', so the
// range uses the (entity, src_id) index where a LIKE would not (and LIKE ignores case).
func RecordRange(id string) (from, to string) { return id + "|", id + "}" }

// Rows calls fn for each stored row matching f, in the order sent.
func (a *DB) Rows(ctx context.Context, f Filter, fn func(Row) error) error {
	q := `SELECT s.seq, s.call_id, s.run, s.entity, s.src_id, s.step, s.operation, s.method, s.path,
		s.http_status, s.dst_id, s.body_hash, s.sent_at, COALESCE(r.mapping_hash, ''), s.body
		FROM sent s LEFT JOIN runs r ON r.run = s.run WHERE 1=1`
	var args []any
	if f.Run != "" {
		q += ` AND s.run = ?`
		args = append(args, f.Run)
	}
	if f.Entity != "" {
		q += ` AND s.entity = ?`
		args = append(args, f.Entity)
	}
	if f.SrcID != "" {
		q += ` AND s.src_id = ?`
		args = append(args, f.SrcID)
	}
	if f.Record != "" {
		from, to := RecordRange(f.Record)
		q += ` AND (s.src_id = ? OR (s.src_id >= ? AND s.src_id < ?))`
		args = append(args, f.Record, from, to)
	}
	q += ` ORDER BY s.seq`
	rows, err := a.db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Row
		var blob []byte
		if err := rows.Scan(&r.Seq, &r.CallID, &r.Run, &r.Entity, &r.SrcID, &r.Step, &r.Operation, &r.Method,
			&r.Path, &r.HTTPStatus, &r.DstID, &r.BodyHash, &r.SentAt, &r.MappingHash, &blob); err != nil {
			return err
		}
		if r.Body, err = decompress(blob); err != nil {
			return fmt.Errorf("audit: body %d: %w", r.Seq, err)
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// IncompleteRuns lists the runs whose bodies are not all kept (an audit write failed), in
// the order started.
func (a *DB) IncompleteRuns(ctx context.Context) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT run FROM runs WHERE incomplete = 1 ORDER BY started, run`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Count is the number of stored bodies.
func (a *DB) Count(ctx context.Context) (int64, error) {
	var n int64
	err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sent`).Scan(&n)
	return n, err
}

// QuickCheck runs SQLite's quick_check on the file.
func (a *DB) QuickCheck(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx, `PRAGMA quick_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var bad []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return err
		}
		if s != "ok" {
			bad = append(bad, s)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("audit: quick_check: %v", bad)
	}
	return rows.Err()
}

// HashDir is the hash of a folder's files (names and contents, sorted by name): the mapping
// a run's bodies were built with. "" when the folder cannot be read.
func HashDir(dir string) string {
	var names []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			return ""
		}
		rel, _ := filepath.Rel(dir, n)
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(b))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
