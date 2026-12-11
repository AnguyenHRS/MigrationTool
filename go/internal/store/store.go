// Package store is the SQLite job store: one row per (entity, V5 ID, step) with its status,
// cloud ID and last error, so a run can stop at any point and resume without duplicates.
//
// It never holds request or response bodies, so no card data or token can land in it
// (hard rule 2); error texts are scrubbed of card-like numbers before they are written.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/crashpoint"

	_ "modernc.org/sqlite" // pure Go driver, registered as "sqlite" (go/CLAUDE.md: no cgo)
)

// Status of a job. Allowed moves (anything else is ErrTransition):
//
//	pending  -> inflight            Begin: a call is about to be made
//	pending  -> waiting             a referenced record has no cloud ID yet
//	waiting  -> pending | waiting   Release once the dependency is done
//	inflight -> inflight            Begin again (verify attempt) or Unknown (timeout, 5xx)
//	inflight -> done | failed       the call gave a definite answer
//	failed   -> pending             Enqueue or Retry: every run tries a failed job again
type Status string

const (
	Pending  Status = "pending"
	Waiting  Status = "waiting"
	Inflight Status = "inflight"
	Done     Status = "done"
	Failed   Status = "failed"
)

// Entities and steps used so far; later phases add steps (check-in, ...).
const (
	EntityProfile     = "profile"
	EntityReservation = "reservation"
	EntityBlock       = "block" // SrcID = V5 block code (inventoryBlockGroupingCode)
	EntityStay        = "stay"  // SrcID = "<V5 reservation ID>.<leg>"; DstID = cloud stay record ID
	EntityRate        = "rate"  // SrcID = V5 rate code; DstID = cloud rate plan code (phase 13)
	// EntityPackage: SrcID = V5 package code; DstID = cloud package code (phase 15).
	EntityPackage = "package"
	// EntityRestriction: one replayed closing (phase 14); SrcID = its key
	// ("hotel|<rate or *>|<code>|<start>..<end>" or "block:<code>|<code>|<start>..<end>").
	EntityRestriction = "restriction"
	// EntityRoomStatus: a room's housekeeping status from the room-status utility (phase 16a);
	// SrcID = cloud room number, Step = the status set (Clean, Dirty, ...), DstID = that status.
	EntityRoomStatus = "roomStatus"
	// EntityOutOfOrder: an out-of-order or out-of-service range from the OOO/OOS utility (phase
	// 16b); SrcID = "<cloud room>|<V5 begin date>", Step = OO or OS, DstID = "<reason> <start>..<end>".
	EntityOutOfOrder = "outOfOrder"
	// EntityDeposit: a V5 deposit posted on its migrated reservation (deposit ledger, phase 16c);
	// SrcID = V5 reservation ID (RESV_NAME_ID), Step = StepDeposit, DstID = cloud reservation ID.
	EntityDeposit = "deposit"
	StepDeposit   = "deposit"
	// EntityGuestLedger: a V5 guest-ledger window balance posted on its in-house reservation
	// (phase 16d); SrcID = "<V5 confirmation>/<window>", Step = StepPosting, DstID = cloud reservation ID.
	EntityGuestLedger = "guestLedger"
	StepPosting       = "posting"
	// EntityARLedger: a V5 open invoice posted as an AR old balance (phase 16e); SrcID =
	// "<account number>/<invoice number>", Step = StepPosting, DstID = cloud AR account ID.
	EntityARLedger = "arLedger"
	// EntityStampRemoval: the V5 ID stamp keyword removed from a migrated profile (phase 22c);
	// SrcID = V5 profile ID, Step = StepRemove, DstID = cloud profile ID.
	EntityStampRemoval = "stampRemoval"
	// EntityMissingData: one CSV line of Update missing data added to a record (phase 24a);
	// SrcID = "<V5 ID>|<content hash>", Step = the field ("profile-note"), DstID = cloud record ID.
	EntityMissingData = "missingData"
	StepRemove        = "remove"
	StepCreate        = "create"
	StepARAccount     = "arAccount" // profile's AR account; DstID = cloud account ID
	StepRouting       = "routing"   // reservation's routing instructions; DstID = cloud reservation ID
	// StepRoomRouting: a reservation's routing to other reservations (phase 17l, post-phase after
	// every create); DstID = cloud reservation ID.
	StepRoomRouting = "roomRouting"
	// StepFixedCharges: a reservation's fixed charges posted with postFixedCharges and read back
	// (phase 17c); DstID = cloud reservation ID.
	StepFixedCharges = "fixedCharges"
	// StepKeywords: a profile's keywords added with putProfile after the create and read back
	// (phase 17e); DstID = cloud profile ID.
	StepKeywords = "keywords"
	// StepPreferences: a profile's preferences posted with postPreference after the create and
	// read back (phase 17r); DstID = cloud profile ID.
	StepPreferences = "preferences"
	// StepNegotiatedRates: a profile's negotiated rates posted with postNegotiatedRates after
	// the rates and read back (phase 17g); DstID = cloud profile ID.
	StepNegotiatedRates = "negotiatedRates"
	// StepRelationships: one profile relationship posted with postProfileRelationship after all
	// profiles (phase 17t). SrcID is "<source V5 ID>><target V5 ID>"; DstID the two cloud IDs.
	StepRelationships = "relationships"
	// StepCommissionAccount: a travel agent's commission account set with
	// setProfileCommissionAccount after the create (phase 17m); DstID = the cloud profile ID.
	StepCommissionAccount = "commissionAccount"
	// StepProfileRouting: a profile's routing codes set with changeProfileCashieringDetails
	// after the create and read back (phase 31a); DstID = the cloud profile ID.
	StepProfileRouting = "profileRouting"
	// StepCombineShare: the joining leg of a share is combined with its main leg (post-phase
	// combineShares); job of the joining leg, DstID = cloud ID of the main leg.
	StepCombineShare = "combineShare"
	// StepBlockStatus: a new block moved from its start status (INQ) to its V5 status;
	// DstID = cloud block ID.
	StepBlockStatus = "status"
	// StepBlockGrid: a block's room grid set with putBlockAllocation and read back; DstID =
	// cloud block ID. Waiting (on "availability") while the house lacks the rooms.
	StepBlockGrid = "grid"
	// StepBlockCancel: a block in OPERA Cloud cancelled, lost or refused in V5 after the load,
	// moved to that status with putBlockStatus (phase 59g); DstID = cloud block ID, Label = the
	// cancelled export's OXI label, so an older active export is not sent over it.
	StepBlockCancel = "blockCancel"
	// StepBlockRates: a block's V5 rates sent past its start status (RATES only), after a shift
	// (phase 59l: OPERA's putBlockShift sets them to 0) or a V5 rate change (phase 59m); DstID =
	// cloud block ID. Failed while OPERA refuses them, so the next post's version check reopens
	// the block update and sends them.
	StepBlockRates = "blockRates"
	// StepCheckIn: an in-house reservation checked in (post-phase checkIn), its room assigned
	// first when it had none; DstID = cloud reservation ID.
	StepCheckIn = "checkIn"
	// StepBlockLink: a reservation posted before its block existed gets the block with
	// putReservation once the block is posted; FileHash = "<V5 block code>|<file hash>",
	// DstID = cloud reservation ID. Waiting on "block:<code>" until then.
	StepBlockLink = "blockLink"
	// StepCancel: a reservation cancelled in V5 cancelled in the cloud (post-phase
	// cancellationSync); DstID = the cloud cancellation number (the cloud reservation ID when
	// the answer has none); Label = the cancelled export's OXI label (phase 59f, 0 before it).
	StepCancel = "cancel"
	// StepReinstate: a reservation the cancel step cancelled, whose newest V5 message is active
	// again (V5 reinstated it, phase 59f), reinstated with putReinstateReservation; DstID = cloud
	// reservation ID, Label = the active export's OXI label. The cancel job keeps the label of the
	// cancellation it sent, so a reinstate is due while the cancel's label is the higher one.
	StepReinstate = "reinstate"
	// StepRateSchedules: a new rate plan's schedules posted with postRatePlanSchedules (phase
	// 13); DstID = cloud rate plan code. Made before the create, so a crash cannot leave a plan
	// without its schedules.
	StepRateSchedules = "rateSchedules"
	// StepUpdate: a record already in OPERA Cloud updated from a newer export (phase 19,
	// setting updateChangedRecords); FileHash = hash of the transformed body now in the cloud
	// (seeded at the create, so an export that changed only cosmetically sends nothing), DstID
	// = the cloud ID.
	StepUpdate = "update"
)

// Action is what the posting layer must do next with a job.
type Action string

const (
	// ActionCreate: nothing was sent yet; create.
	ActionCreate Action = "create"
	// ActionVerifyThenCreate: a create was sent and its outcome is unknown (timeout, 5xx,
	// crash). Search the cloud first (profile duplicate search, reservation by PMSID) and
	// create only if nothing is found. A create is never retried blindly (decisions.md).
	ActionVerifyThenCreate Action = "verifyThenCreate"
	ActionSkip             Action = "skip" // done
	ActionWait             Action = "wait" // waiting on another record
	ActionNone             Action = "none" // failed: retried only on request
)

// ErrTransition: the job is not in a status the requested move starts from.
var ErrTransition = errors.New("status transition not allowed")

// Job is one row of the store.
type Job struct {
	Entity    string
	SrcID     string // V5 ID
	Step      string
	Status    Status
	DstID     string // cloud ID once done
	Attempt   int    // number of Begin calls
	LastError string // scrubbed
	WaitingOn string // V5 IDs this job waits for, comma separated
	File      string // source file, for reports
	FileHash  string // SHA-256 of the source file, to notice a changed export
	Mark      string // MarkManual: written done by `resolve apply`, nothing sent (schema 8)
	// Label: the OXI label of the export a create or an update sent (schema 16, phase 59b); an
	// update job keeps the highest one sent. 0 = unknown.
	Label     int64
	UpdatedAt time.Time
}

// NextAction tells the posting layer what to do with the job; see the Action constants.
func (j Job) NextAction() Action {
	switch j.Status {
	case Pending:
		return ActionCreate
	case Inflight:
		return ActionVerifyThenCreate
	case Done:
		return ActionSkip
	case Waiting:
		return ActionWait
	default:
		return ActionNone
	}
}

// Store wraps one SQLite database file.
type Store struct {
	db       *sql.DB
	path     string // the store file (backups go next to it, phase 32e)
	readOnly bool
	version  int          // schema version of the file (a read-only store may be older)
	unlock   func() error // frees the run lock of a writable store; nil when read-only

	maskMu  sync.RWMutex
	secrets []string // card tokens of the run, removed from every stored text (SetSecrets)

	dur durable // write-error hook and result journal of the run (phase 32c, durable.go)

	calls callQueue // read calls logged in batches (phase 55c, calls.go)
}

// schemaVersion 2 adds the original tool's structure (schema.go); 3 the Stay view (phase 12);
// 4 marks both legs of a share as shared (phase 18a); 5 the read-back of reservation tracking
// (phase 20f); 6 the availability read-back (phase 20g1); 7 its details (phase 20g2); 8 the
// mark of a record resolved by hand (phase 23c, resolve.go); 9 the child age notes (phase 26b,
// childages.go); 10 the share legs, the old tool's share columns (phase 18a, share.go); 11 a
// combine job of a broken share no longer counts as done (phase 18k, share.go); 12 the index
// jobs_file (UpdateFileStatuses); 13 the run that last moved a job, jobs.run_id (phase 32d,
// recover.go); 14 the store's own ID, table meta (phase 32m, hotel.go); 15 the in-house
// read-back (phase 37j, inhouse.go); 16 the OXI label of the version sent, jobs.label (phase
// 59b, label.go).
const schemaVersion = 16

const schema = `
CREATE TABLE jobs (
	entity     TEXT NOT NULL,
	src_id     TEXT NOT NULL,
	step       TEXT NOT NULL,
	status     TEXT NOT NULL CHECK (status IN ('pending','waiting','inflight','done','failed')),
	dst_id     TEXT NOT NULL DEFAULT '',
	attempt    INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	waiting_on TEXT NOT NULL DEFAULT '',
	file       TEXT NOT NULL DEFAULT '',
	file_hash  TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL,
	PRIMARY KEY (entity, src_id, step),
	CHECK (status <> 'done' OR dst_id <> '')
);
CREATE INDEX jobs_status ON jobs (status);
CREATE TABLE runs (
	id       TEXT PRIMARY KEY,
	mode     TEXT NOT NULL,
	started  TEXT NOT NULL,
	finished TEXT NOT NULL DEFAULT '',
	summary  TEXT NOT NULL DEFAULT ''
);`

// migrationV12 indexes the jobs of a file: UpdateFileStatuses looks up the create jobs of
// every RawFile row by file name, and without the index each lookup read the whole jobs
// table (PDXSIN-UAT, 5001 files and 6012 jobs: about 100 s after every post, 0.03 s with it).
const migrationV12 = `CREATE INDEX IF NOT EXISTS jobs_file ON jobs (file, step);`

// Open opens or creates the store at path. WAL with synchronous=FULL makes every committed
// status change survive a killed process or a power cut. It takes the store's run lock until
// Close: a second writable Open (another post, the app and the CLI at once) fails with
// ErrLocked instead of racing this run (read-only opens are not locked).
//
// It never creates an empty store in place of a lost one (phase 32e): when the file is missing
// but the runs folder shows a live post, it returns ErrMissing (Restore or StartNew are the two
// ways out). A damaged file gives ErrCorrupt.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && HasPostHistory(RunsDir(path)) {
		return nil, MissingError(path)
	}
	return openNew(path)
}

// openNew is Open without the missing-store refusal (StartNew, after the user confirmed).
func openNew(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("job store: %w", err)
	}
	unlock, err := runLock(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)")
	if err != nil {
		unlock()
		return nil, fmt.Errorf("job store: %w", err)
	}
	// One connection: SQLite has one writer anyway, and it keeps the busy handling simple
	// for the worker pool.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path, unlock: unlock}
	if err := s.migrate(); err != nil {
		s.Close()
		if isCorrupt(err) {
			return nil, CorruptError(path, err.Error())
		}
		return nil, err
	}
	return s, nil
}

// OpenReadOnly opens an existing store without changing it (post --dry-run). It returns
// os.ErrNotExist when there is no store yet; a dry run never creates one.
func OpenReadOnly(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("job store: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, readOnly: true}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		db.Close()
		return nil, fmt.Errorf("job store %s: %w", path, err)
	}
	if v < 1 || v > schemaVersion {
		db.Close()
		return nil, fmt.Errorf("job store %s: schema version %d, want 1 to %d", path, v, schemaVersion)
	}
	s.version = v // read-only: an older store is read as it is (report, dry run)
	return s, nil
}

// Close copies the write-ahead log into the store file as far as no reader needs it (phase
// 32e; PASSIVE never waits, so a Close is never held by the app reading the store), closes the
// database, then frees the run lock. A checkpoint that cannot finish is no error: the log
// keeps the writes and the next open applies them.
func (s *Store) Close() error {
	s.stopCalls() // the read rows still queued are committed first (phase 55c)
	s.closeJournal()
	var err error
	if !s.readOnly {
		s.db.ExecContext(context.Background(), `PRAGMA wal_checkpoint(PASSIVE)`)
	}
	if e := s.db.Close(); err == nil {
		err = e
	}
	if s.unlock != nil {
		if e := s.unlock(); err == nil {
			err = e
		}
		s.unlock = nil
	}
	return err
}

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("job store: %w", err)
	}
	if v == schemaVersion {
		s.version = v
		return s.ensureIndexes()
	}
	if v > schemaVersion {
		return fmt.Errorf("job store: schema version %d is newer than this tool (%d)", v, schemaVersion)
	}
	// A store of an older version is copied before it is upgraded (phase 32e); without the copy
	// it is not upgraded. A new file (version 0) has nothing to copy.
	if v > 0 {
		name := fmt.Sprintf("store-%s-before-v%d", time.Now().Format("20060102-150405"), schemaVersion)
		if _, err := s.Backup(name); err != nil {
			return fmt.Errorf("job store: not upgraded from version %d to %d: %w", v, schemaVersion, err)
		}
	}
	// One transaction from the file's version to the current one, so a store is never left
	// half migrated.
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("job store: %w", err)
	}
	defer tx.Rollback()
	steps := []string{schema, migrationV2, migrationV3, migrationV4, migrationV5, migrationV6, migrationV7, migrationV8, migrationV9, migrationV10, migrationV11, migrationV12, migrationV13, migrationV14, migrationV15, migrationV16} // to version 1 … 16
	for _, ddl := range steps[v:] {
		// A store set back to an older version keeps its columns.
		if ddl == migrationV13 && hasColumn(tx, "jobs", "run_id") {
			ddl = migrationV13Index
		}
		if ddl == migrationV16 && hasColumn(tx, "jobs", "label") {
			continue
		}
		if _, err := tx.Exec(ddl); err != nil {
			return fmt.Errorf("job store schema (version %d to %d): %w", v, schemaVersion, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("job store: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.version = schemaVersion
	return s.ensureIndexes()
}

// ensureIndexes adds the indexes that need no schema version (phase 47): an older build opens
// a store that has them, so they never lock a store to this build. jobs_dst serves
// CreatesWithCloudID, run for every profile re-sent with resendUnchangedRecords (the
// shared-profile guard) and for every share leg.
func (s *Store) ensureIndexes() error {
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS jobs_dst ON jobs (entity, step, dst_id)`); err != nil {
		return fmt.Errorf("job store index: %w", err)
	}
	return nil
}

// Enqueue adds a job as pending, or returns the existing job, so a re-run picks up where the
// last one stopped. When the source file changed (another hash):
//   - a failed job becomes pending again on every run, changed export or not: the fix may be
//     in OPERA Cloud or the mapping (user decision 2026-10-23). Safe, as every step reads the
//     cloud before it sends (a record found there is done, never created twice);
//   - a done job keeps the hash it was posted from, so the caller can warn on every run
//     that the cloud record is older than the export (Job.FileHash differs from fileHash).
func (s *Store) Enqueue(ctx context.Context, entity, srcID, step, file, fileHash string) (Job, error) {
	if s.readOnly {
		return Job{}, errors.New("job store is read-only")
	}
	_, err := s.exec(ctx, s.db, `
		INSERT INTO jobs (entity, src_id, step, status, file, file_hash, updated_at, created_at)
		VALUES (?, ?, ?, 'pending', ?, ?, ?, ?)
		ON CONFLICT (entity, src_id, step) DO UPDATE SET
			file = excluded.file,
			status = CASE WHEN jobs.status = 'failed' THEN 'pending' ELSE jobs.status END,
			last_error = CASE WHEN jobs.status = 'failed' THEN '' ELSE jobs.last_error END,
			updated_at = CASE WHEN jobs.status = 'failed' THEN excluded.updated_at ELSE jobs.updated_at END,
			file_hash = CASE WHEN jobs.status = 'done' THEN jobs.file_hash ELSE excluded.file_hash END`,
		entity, srcID, step, file, fileHash, now(), now())
	if err != nil {
		return Job{}, fmt.Errorf("enqueue %s %s: %w", entity, srcID, err)
	}
	j, _, err := s.Get(ctx, entity, srcID, step)
	return j, err
}

// Requeue makes a job pending for a new version (phase 19): a new job is added as pending; an
// existing done, failed or pending job with another hash becomes pending with that hash; the
// same hash done stays done (that version is in the cloud). An inflight job is left inflight:
// its answer was lost, so the caller reads the cloud before it sends anything again.
//
// label is the OXI label of the export (phase 59b, 0 = unknown); the job keeps the highest label
// it was given, so an export without one never lowers it.
func (s *Store) Requeue(ctx context.Context, entity, srcID, step, file, hash string, label int64) (Job, error) {
	if s.readOnly {
		return Job{}, errors.New("job store is read-only")
	}
	_, err := s.exec(ctx, s.db, `
		INSERT INTO jobs (entity, src_id, step, status, file, file_hash, updated_at, created_at, label)
		VALUES (?, ?, ?, 'pending', ?, ?, ?, ?, ?)
		ON CONFLICT (entity, src_id, step) DO UPDATE SET
			label = MAX(jobs.label, excluded.label),
			file = excluded.file,
			status = CASE WHEN jobs.status = 'inflight' THEN jobs.status
				WHEN jobs.status = 'done' AND jobs.file_hash = excluded.file_hash THEN jobs.status
				ELSE 'pending' END,
			last_error = CASE WHEN jobs.status = 'inflight' THEN jobs.last_error
				WHEN jobs.status = 'done' AND jobs.file_hash = excluded.file_hash THEN jobs.last_error
				ELSE '' END,
			attempt = CASE WHEN jobs.file_hash = excluded.file_hash THEN jobs.attempt ELSE 0 END,
			mark = CASE WHEN jobs.mark = '`+MarkNotNeeded+`' AND jobs.status <> 'inflight'
				AND NOT (jobs.status = 'done' AND jobs.file_hash = excluded.file_hash) THEN '' ELSE jobs.mark END,
			file_hash = CASE WHEN jobs.status = 'inflight' THEN jobs.file_hash ELSE excluded.file_hash END,
			updated_at = excluded.updated_at`,
		entity, srcID, step, file, hash, now(), now(), label)
	if err != nil {
		return Job{}, fmt.Errorf("requeue %s %s: %w", entity, srcID, err)
	}
	j, _, err := s.Get(ctx, entity, srcID, step)
	return j, err
}

// Seed records a job as done without a call (phase 19: the body hash of a record just created,
// under StepUpdate); an existing job is left as it is. A create seeds its version with DoneSeed.
func (s *Store) Seed(ctx context.Context, entity, srcID, step, file, hash, dstID string) error {
	if s.readOnly {
		return errors.New("job store is read-only")
	}
	if _, err := s.exec(ctx, s.db, seedSQL, entity, srcID, step, dstID, file, hash, now(), now(), 0); err != nil {
		return fmt.Errorf("seed %s %s: %w", entity, srcID, err)
	}
	return nil
}

// seedSQL's last parameter is the OXI label of the version (phase 59b, 0 = unknown).
const seedSQL = `
	INSERT INTO jobs (entity, src_id, step, status, dst_id, file, file_hash, updated_at, created_at, label)
	VALUES (?, ?, ?, 'done', ?, ?, ?, ?, ?, ?)
	ON CONFLICT (entity, src_id, step) DO NOTHING`

// Get returns a job; ok is false when it does not exist.
func (s *Store) Get(ctx context.Context, entity, srcID, step string) (Job, bool, error) {
	return s.getOn(ctx, s.db, entity, srcID, step)
}

// jobColumns are the columns scanJob reads.
func (s *Store) jobColumns() string {
	return `entity, src_id, step, status, dst_id, attempt, last_error, waiting_on, file, file_hash, ` + s.markColumn() + `, ` + s.labelColumn() + `, updated_at`
}

func (s *Store) getOn(ctx context.Context, q querier, entity, srcID, step string) (Job, bool, error) {
	row := q.QueryRowContext(ctx, `SELECT `+s.jobColumns()+`
		FROM jobs WHERE entity = ? AND src_id = ? AND step = ?`, entity, srcID, step)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, fmt.Errorf("get %s %s: %w", entity, srcID, err)
	}
	return j, true, nil
}

// DstID returns the cloud ID of a record whose create is done.
func (s *Store) DstID(ctx context.Context, entity, srcID string) (string, bool, error) {
	j, ok, err := s.Get(ctx, entity, srcID, StepCreate)
	if err != nil || !ok || j.Status != Done {
		return "", false, err
	}
	return j.DstID, true, nil
}

// Counts returns the number of jobs per entity and status.
func (s *Store) Counts(ctx context.Context) (map[string]map[Status]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT entity, status, COUNT(*) FROM jobs GROUP BY entity, status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[Status]int{}
	for rows.Next() {
		var e string
		var st Status
		var n int
		if err := rows.Scan(&e, &st, &n); err != nil {
			return nil, err
		}
		if out[e] == nil {
			out[e] = map[Status]int{}
		}
		out[e][st] = n
	}
	return out, rows.Err()
}

// Begin marks a call as about to be sent (pending or inflight -> inflight) and counts the
// attempt. It is committed before the request leaves, so a crash leaves the job inflight.
func (s *Store) Begin(ctx context.Context, j Job) (Job, error) {
	return s.move(ctx, j, []Status{Pending, Inflight}, Inflight, "attempt = attempt + 1")
}

// Done records the cloud ID (inflight -> done). Like Fail and Unknown it is the result of a
// call already sent, so it is written even when the run is cancelled (DoneSeed).
func (s *Store) Done(ctx context.Context, j Job, dstID string) (Job, error) {
	return s.DoneSeed(ctx, j, dstID, nil)
}

// doneSet is the SET part of a done move. A combine job of a broken share joined again is no
// longer marked (MarkShareBroken), nor a block link closed as not needed and made after all
// (MarkNotNeeded, phase 59c).
const doneSet = "dst_id = ?, last_error = '', mark = CASE WHEN mark IN ('" + MarkShareBroken + "', '" + MarkNotNeeded + "') THEN '' ELSE mark END"

// clearNotNeeded is the SET part that drops MarkNotNeeded from a job moved back to pending.
const clearNotNeeded = "mark = CASE WHEN mark = '" + MarkNotNeeded + "' THEN '' ELSE mark END"

// Fail records a definite failure, e.g. a validation error from OHIP (inflight -> failed).
func (s *Store) Fail(ctx context.Context, j Job, cause string) (Job, error) {
	cause = Scrub(cause)
	line := ResultLine{Entity: j.Entity, SrcID: j.SrcID, Step: j.Step, Status: Failed, LastError: cause}
	return s.result(ctx, line, func(ctx context.Context) (Job, error) {
		return s.moveOnce(ctx, j, []Status{Inflight}, Failed, "last_error = ?", cause)
	})
}

// Unknown records that the outcome of a sent call is not known (timeout, 5xx). The job
// stays inflight, so the next attempt verifies before creating.
func (s *Store) Unknown(ctx context.Context, j Job, cause string) (Job, error) {
	cause = Scrub(cause)
	line := ResultLine{Entity: j.Entity, SrcID: j.SrcID, Step: j.Step, Status: Inflight, LastError: cause}
	return s.result(ctx, line, func(ctx context.Context) (Job, error) {
		return s.moveOnce(ctx, j, []Status{Inflight}, Inflight, "last_error = ?", cause)
	})
}

// Wait parks a job until the listed records have cloud IDs (pending or waiting -> waiting).
func (s *Store) Wait(ctx context.Context, j Job, on []string) (Job, error) {
	return s.move(ctx, j, []Status{Pending, Waiting}, Waiting, "waiting_on = ?", strings.Join(on, ","))
}

// Release makes a waiting job pending again.
func (s *Store) Release(ctx context.Context, j Job) (Job, error) {
	return s.move(ctx, j, []Status{Waiting}, Pending, "waiting_on = ''")
}

// Reject records a job that can never be posted, before any call is sent (pending or waiting
// -> failed), e.g. a rate that is not ACTIVE in V5. No attempt is counted.
func (s *Store) Reject(ctx context.Context, j Job, cause string) (Job, error) {
	return s.move(ctx, j, []Status{Pending, Waiting}, Failed, "last_error = ?, waiting_on = ''", Scrub(cause))
}

// Retry makes a failed job pending again, for steps that read their job instead of enqueuing it.
func (s *Store) Retry(ctx context.Context, j Job) (Job, error) {
	return s.move(ctx, j, []Status{Failed}, Pending, "last_error = ''")
}

// Reopen makes a done job pending again, keeping its version, when the record in OPERA Cloud
// no longer matches what that version sent (phase 19d: a rate schedule that lost its packages).
func (s *Store) Reopen(ctx context.Context, j Job, cause string) (Job, error) {
	return s.move(ctx, j, []Status{Done}, Pending, "last_error = ?, "+clearNotNeeded, Scrub(cause))
}

// move changes the status only if the current one is in from, in one statement, so two
// workers can never both move the same job. A failed write is reported to the run.
func (s *Store) move(ctx context.Context, j Job, from []Status, to Status, set string, args ...any) (Job, error) {
	out, err := s.moveOnce(ctx, j, from, to, set, args...)
	if err != nil && ctx.Err() == nil {
		s.writeFailed(err)
	}
	return out, err
}

// moveOnce is move without the report (a result write reports once, after its retries).
func (s *Store) moveOnce(ctx context.Context, j Job, from []Status, to Status, set string, args ...any) (Job, error) {
	if s.readOnly {
		return Job{}, errors.New("job store is read-only")
	}
	if err := crashpoint.StoreFault(); err != nil {
		return Job{}, err
	}
	return s.moveOn(ctx, s.db, j, from, to, set, args...)
}

// errNoJob: the job to move does not exist (a caller's mistake, never retried).
var errNoJob = errors.New("no such job")

// moveOn is the move on a database or a transaction: one UPDATE … RETURNING, so the job comes
// back from the same statement; only a refused move reads the job again, for the message.
func (s *Store) moveOn(ctx context.Context, q querier, j Job, from []Status, to Status, set string, args ...any) (Job, error) {
	marks := strings.TrimSuffix(strings.Repeat("?,", len(from)), ",")
	// run_id: the run that moved the job last, so a run killed midway can be summed up from
	// the store at the next start (phase 32d).
	query := `UPDATE jobs SET status = ?, updated_at = ?, run_id = ?, ` + set +
		` WHERE entity = ? AND src_id = ? AND step = ? AND status IN (` + marks + `) RETURNING ` + s.jobColumns()
	params := append([]any{to, now(), s.currentRun()}, args...)
	params = append(params, j.Entity, j.SrcID, j.Step)
	for _, f := range from {
		params = append(params, f)
	}
	updated, err := scanJob(q.QueryRowContext(ctx, query, params...))
	if err == nil {
		return updated, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Job{}, fmt.Errorf("%s %s -> %s: %w", j.Entity, j.SrcID, to, err)
	}
	cur, ok, err := s.getOn(ctx, q, j.Entity, j.SrcID, j.Step)
	if err != nil {
		return Job{}, err
	}
	if !ok {
		return Job{}, fmt.Errorf("%s %s: %w", j.Entity, j.SrcID, errNoJob)
	}
	return Job{}, fmt.Errorf("%s %s: %s -> %s: %w", j.Entity, j.SrcID, cur.Status, to, ErrTransition)
}

// StartRun records a run (mode "dry-run" or "post") and returns its ID.
func (s *Store) StartRun(ctx context.Context, id, mode string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO runs (id, mode, started) VALUES (?, ?, ?)`, id, mode, now())
	return err
}

// FinishRun stores the run summary (JSON).
func (s *Store) FinishRun(ctx context.Context, id, summary string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET finished = ?, summary = ? WHERE id = ?`, now(), summary, id)
	return err
}

// Run is one row of the runs table.
type Run struct {
	ID       string
	Mode     string // "post" or "dry-run"
	Started  time.Time
	Finished time.Time // zero while running, or when the run was killed
	Summary  string    // JSON, "" when not finished
}

// ErrNoRun: the store has no such run (or no run of the mode asked for).
var ErrNoRun = errors.New("no such run")

// GetRun returns the run with this ID.
func (s *Store) GetRun(ctx context.Context, id string) (Run, error) {
	return s.oneRun(ctx, `SELECT id, mode, started, finished, summary FROM runs WHERE id = ?`, id)
}

// LatestRun returns the last started run of a mode.
func (s *Store) LatestRun(ctx context.Context, mode string) (Run, error) {
	return s.oneRun(ctx, `SELECT id, mode, started, finished, summary FROM runs WHERE mode = ? ORDER BY started DESC LIMIT 1`, mode)
}

func (s *Store) oneRun(ctx context.Context, q string, arg string) (Run, error) {
	var r Run
	var started, finished string
	err := s.db.QueryRowContext(ctx, q, arg).Scan(&r.ID, &r.Mode, &started, &finished, &r.Summary)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNoRun
	}
	if err != nil {
		return Run{}, fmt.Errorf("run %s: %w", arg, err)
	}
	r.Started, _ = time.Parse(time.RFC3339Nano, started)
	if finished != "" {
		r.Finished, _ = time.Parse(time.RFC3339Nano, finished)
	}
	return r, nil
}

// Jobs returns the jobs last changed in [from, to], or every job when both are zero, ordered
// by entity, V5 ID and step. A job a run only skipped keeps its earlier time.
func (s *Store) Jobs(ctx context.Context, from, to time.Time) ([]Job, error) {
	// Filtered here, not in SQL: RFC 3339 times with a varying number of decimals do not
	// sort as text.
	all := from.IsZero() && to.IsZero()
	rows, err := s.db.QueryContext(ctx, `SELECT `+s.jobColumns()+`
		FROM jobs ORDER BY entity, src_id, step`)
	if err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("jobs: %w", err)
		}
		if all || (!j.UpdatedAt.Before(from) && !j.UpdatedAt.After(to)) {
			out = append(out, j)
		}
	}
	return out, rows.Err()
}

// RetrySteps returns a record's steps after its create that a post of its file sends again:
// failed, pending or inflight (phase 35c), ordered by step. Waiting steps wait on another
// record and the create and update steps are planned on their own, so none of them is listed.
func (s *Store) RetrySteps(ctx context.Context, entity, srcID string) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+s.jobColumns()+`
		FROM jobs WHERE entity = ? AND src_id = ? AND step NOT IN (?, ?) AND status IN (?, ?, ?)
		ORDER BY step`, entity, srcID, StepCreate, StepUpdate, Failed, Pending, Inflight)
	if err != nil {
		return nil, fmt.Errorf("steps of %s %s: %w", entity, srcID, err)
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("steps of %s %s: %w", entity, srcID, err)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

type scanner interface{ Scan(...any) error }

func scanJob(r scanner) (Job, error) {
	var j Job
	var updated string
	err := r.Scan(&j.Entity, &j.SrcID, &j.Step, &j.Status, &j.DstID, &j.Attempt, &j.LastError, &j.WaitingOn, &j.File, &j.FileHash, &j.Mark, &j.Label, &updated)
	if err != nil {
		return Job{}, err
	}
	j.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return j, nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// cardLike matches 13-19 digits, possibly split by single spaces or dashes, as a card number
// would be written in an error text.
var (
	cardLike = regexp.MustCompile(`\d(?:[ -]?\d){12,18}`)
	nonDigit = regexp.MustCompile(`\D`)
)

// maxErrorLen keeps one error from bloating the store.
const maxErrorLen = 2000

// Scrub prepares an error text for the store: card-like numbers keep their last 4 digits
// only, and long texts are cut. Reservation posting (8b) also removes the provider tokens
// it knows.
func Scrub(s string) string {
	s = cardLike.ReplaceAllStringFunc(s, func(m string) string {
		digits := nonDigit.ReplaceAllString(m, "")
		return strings.Repeat("X", len(digits)-4) + digits[len(digits)-4:]
	})
	if len(s) > maxErrorLen {
		s = strings.ToValidUTF8(s[:maxErrorLen], "") + "..."
	}
	return s
}
