package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ---- which job a call belongs to ----

type jobKey struct{}

// JobRef names the job an OHIP call is made for (entity, V5 ID, step).
type JobRef struct {
	Entity string
	SrcID  string
	Step   string
}

// WithJob tags a context with the job its calls belong to, for the HttpRequest log.
func WithJob(ctx context.Context, entity, srcID, step string) context.Context {
	return context.WithValue(ctx, jobKey{}, JobRef{Entity: entity, SrcID: srcID, Step: step})
}

// JobFrom returns the job a context was tagged with (ok false outside a job).
func JobFrom(ctx context.Context) (JobRef, bool) {
	j, ok := ctx.Value(jobKey{}).(JobRef)
	return j, ok
}

// ---- masking (hard rule 2) ----

// SetSecrets names the card tokens of the run; Mask replaces each by [token].
func (s *Store) SetSecrets(tokens []string) {
	s.maskMu.Lock()
	defer s.maskMu.Unlock()
	s.secrets = nil
	for _, t := range tokens {
		if len(strings.TrimSpace(t)) >= 4 { // a very short value would mask ordinary text
			s.secrets = append(s.secrets, t)
		}
	}
}

// Secrets are the run's tokens and card numbers named by SetSecrets (the audit copy removes
// them from the bodies it keeps, phase 33b).
func (s *Store) Secrets() []string {
	s.maskMu.RLock()
	defer s.maskMu.RUnlock()
	return append([]string(nil), s.secrets...)
}

// Mask prepares any text for the store: the run's card tokens become [token], card-like numbers
// keep their last 4 digits, and long texts are cut (Scrub).
func (s *Store) Mask(text string) string {
	s.maskMu.RLock()
	for _, t := range s.secrets {
		text = strings.ReplaceAll(text, t, "[token]")
	}
	s.maskMu.RUnlock()
	return Scrub(text)
}

func (s *Store) writable() error {
	if s.readOnly {
		return errors.New("job store is read-only")
	}
	if s.version < 2 {
		return fmt.Errorf("job store schema version %d has no such table", s.version)
	}
	return nil
}

// ---- reservation confirmation number ----

// SetConfirmation stores the cloud confirmation number of a record's create job.
func (s *Store) SetConfirmation(ctx context.Context, entity, srcID, confirmation string) error {
	if err := s.writable(); err != nil {
		return err
	}
	_, err := s.exec(ctx, s.db, `UPDATE jobs SET dst_confirmation = ? WHERE entity = ? AND src_id = ? AND step = ?`,
		strings.TrimSpace(confirmation), entity, srcID, StepCreate)
	return err
}

// Confirmation returns the stored confirmation number ("" when none).
func (s *Store) Confirmation(ctx context.Context, entity, srcID string) (string, error) {
	if s.version < 2 {
		return "", nil
	}
	var c string
	err := s.db.QueryRowContext(ctx, `SELECT dst_confirmation FROM jobs WHERE entity = ? AND src_id = ? AND step = ?`, entity, srcID, StepCreate).Scan(&c)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return c, nil
}

// ---- RawFile ----

// FileInfo is one XML file a post read (no content: hard rule 2).
type FileInfo struct {
	Filename      string
	Version       string // OXI namespace, e.g. reservation.fidelio.5.0
	Size          int64
	LastWriteTime time.Time
	Hash          string // SHA-256 of the content, as in jobs.file_hash
	Type          string // Profile, Reservation or Allotment
}

// RecordFile adds a file to RawFile: Operation Create the first time its name is seen, Update when
// the same name comes with another content. The same name and content again only touches it.
func (s *Store) RecordFile(ctx context.Context, f FileInfo) error {
	return s.RecordFiles(ctx, []FileInfo{f})
}

// RecordFiles records the files of a post as RecordFile does, in one transaction: one commit
// (one fsync under synchronous=FULL) for the folder instead of one per file (phase 32g).
// Nothing is recorded when a write fails.
func (s *Store) RecordFiles(ctx context.Context, files []FileInfo) error {
	if err := s.writable(); err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := now()
	for _, f := range files {
		sum := sha256.Sum256([]byte(f.Filename + "\x00" + f.Hash))
		id := hex.EncodeToString(sum[:16])
		var seen int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM RawFile WHERE Filename = ?`, f.Filename).Scan(&seen); err != nil {
			return err
		}
		op := "Create"
		if seen > 0 {
			op = "Update"
		}
		// tx.ExecContext, not s.exec: RawFile is a report table, a failure warns and the
		// post goes on (phase 32c), as before.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO RawFile (Id, Filename, Version, FileSize, LastWriteTime, ContentHash, FileType, Operation, CreateDateTime, UpdateDateTime)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (Id) DO UPDATE SET UpdateDateTime = excluded.UpdateDateTime`,
			id, f.Filename, f.Version, f.Size, f.LastWriteTime.UTC().Format(time.RFC3339), f.Hash, f.Type, op, t, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// fileStatusSQL sets a RawFile's FileProcessingStatus from the create jobs of the records it
// holds (a file may hold several, e.g. embedded profiles): the worst of them, Done when all are
// done. A version of a file that appeared after its records were posted from an older one is
// NotUpdated (the tool does not update posted records); files with no job keep their status.
// One text for both updates below, so the rule cannot drift between them.
const fileStatusSQL = `
		UPDATE RawFile SET UpdateDateTime = ?, FileProcessingStatus = COALESCE((
			SELECT CASE WHEN SUM(j.status = 'failed') > 0 THEN 'Failed'
				WHEN SUM(j.status = 'inflight') > 0 THEN 'Unknown'
				WHEN SUM(j.status = 'waiting') > 0 THEN 'Waiting'
				WHEN SUM(j.status = 'pending') > 0 THEN 'Pending'
				WHEN COUNT(*) > 0 THEN 'Done' END
			FROM jobs j WHERE j.file = RawFile.Filename AND j.file_hash = RawFile.ContentHash AND j.step = 'create'),
			(SELECT 'NotUpdated' FROM jobs j WHERE j.file = RawFile.Filename AND j.step = 'create' AND j.status = 'done'
				AND julianday(j.updated_at) < julianday(RawFile.CreateDateTime) LIMIT 1),
			FileProcessingStatus)`

// UpdateFileStatuses sets the FileProcessingStatus of every RawFile (fileStatusSQL). Recovery
// uses it: a replayed results.jsonl may touch the files of any run.
func (s *Store) UpdateFileStatuses(ctx context.Context) error {
	if err := s.writable(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, fileStatusSQL, now())
	return err
}

// fileChunk keeps each IN list well below SQLite's parameter limit.
const fileChunk = 500

// UpdateRunFileStatuses is UpdateFileStatuses for the files a post read and the files of the
// jobs the current run moved (a record verified from an earlier run's file not in the folder),
// in one transaction; the hotel's other files keep their status (phase 32g).
func (s *Store) UpdateRunFileStatuses(ctx context.Context, files []string) error {
	if err := s.writable(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := now()
	for start := 0; start < len(files); start += fileChunk {
		part := files[start:min(start+fileChunk, len(files))]
		args := []any{t}
		for _, f := range part {
			args = append(args, f)
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")
		if _, err := tx.ExecContext(ctx, fileStatusSQL+` WHERE Filename IN (`+marks+`)`, args...); err != nil {
			return err
		}
	}
	// Outside a run, run_id '' would name every job of an older store: only the list then.
	if run := s.currentRun(); run != "" {
		if _, err := tx.ExecContext(ctx, fileStatusSQL+` WHERE Filename IN (SELECT file FROM jobs WHERE run_id = ? AND file <> '')`, t, run); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- HttpRequest ----

// Call is one OHIP call (one try): metadata only, no body, query string or header.
type Call struct {
	RunID    string
	Job      JobRef // empty outside a job (token, catalogue, business date)
	Time     time.Time
	Method   string
	Path     string // URL path only
	Status   int    // 0: no answer; CallPending (-1): a write sent, answer not recorded yet
	Duration time.Duration
	Problem  string // problem text of a non-2xx answer or the transport error; masked here
}

// StartCall adds a write call to HttpRequest before it is sent, with HttpResponseCode -1 (sent,
// no answer recorded yet), so every write that may have reached OPERA Cloud has its row even
// when the process dies before the answer (phase 32c). FinishCall completes it.
func (s *Store) StartCall(ctx context.Context, c Call) (string, error) {
	c.Status = CallPending
	return s.insertCall(ctx, c)
}

// CallPending is the HttpResponseCode of a write call whose answer is not recorded yet.
const CallPending = -1

// FinishCall records the answer of a call started with StartCall.
func (s *Store) FinishCall(ctx context.Context, id string, c Call) error {
	if err := s.writable(); err != nil {
		return err
	}
	_, err := s.exec(ctx, s.db, `UPDATE HttpRequest SET HttpResponseCode = ?, DurationMs = ?, StateDescription = ? WHERE Id = ?`,
		c.Status, c.Duration.Milliseconds(), s.Mask(c.Problem), id)
	return err
}

func (s *Store) insertCall(ctx context.Context, c Call) (string, error) {
	if err := s.writable(); err != nil {
		return "", err
	}
	key, args, err := s.callRow(c)
	if err != nil {
		return "", err
	}
	_, err = s.exec(ctx, s.db, insertCallSQL, args...)
	return key, err
}

const insertCallSQL = `
	INSERT INTO HttpRequest (Id, RunId, ProfileSrcId, ReservationSrcId, BlockSrcId, Step, CreateDateTime,
		RequestMethod, EndPoint, HttpResponseCode, DurationMs, StateDescription)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

// callRow is the row ID and the insertCallSQL arguments of c, masked: built on the caller's
// goroutine, so a batched read costs the writer only its insert.
func (s *Store) callRow(c Call) (string, []any, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", nil, err
	}
	var prof, resv, blk any
	switch c.Job.Entity {
	case EntityProfile:
		prof = c.Job.SrcID
	case EntityReservation:
		resv = c.Job.SrcID
	case EntityBlock:
		blk = c.Job.SrcID
	}
	path := c.Path
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i] // query strings can hold guest names
	}
	key := hex.EncodeToString(id[:])
	return key, []any{key, c.RunID, prof, resv, blk, c.Job.Step, c.Time.UTC().Format(time.RFC3339Nano),
		c.Method, s.Mask(path), c.Status, c.Duration.Milliseconds(), s.Mask(c.Problem)}, nil
}

// CallCount is the number of calls per HTTP answer code of a run ("" = every run).
func (s *Store) CallCount(ctx context.Context, runID string) (map[int]int, error) {
	out := map[int]int{}
	if s.version < 2 {
		return out, nil
	}
	s.FlushCalls() // the reads still queued count too
	q, args := `SELECT HttpResponseCode, COUNT(*) FROM HttpRequest GROUP BY 1`, []any{}
	if runID != "" {
		q, args = `SELECT HttpResponseCode, COUNT(*) FROM HttpRequest WHERE RunId = ? GROUP BY 1`, []any{runID}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code, n int
		if err := rows.Scan(&code, &n); err != nil {
			return nil, err
		}
		out[code] = n
	}
	return out, rows.Err()
}

// CallFilter selects write calls for the audit export (phase 33c); empty fields select all.
type CallFilter struct {
	Run    string
	Entity string // profile, reservation or block: HttpRequest attributes no other entity
	Record string // a V5 ID, or an ID that starts with "<ID>|" (update-post jobs)
}

// WriteCall is a write as HttpRequest knows it: no body, no operation.
type WriteCall struct {
	ID     string
	RunID  string
	Entity string // "" when the call belongs to no profile, reservation or block job
	SrcID  string
	Step   string
	Time   string
	Method string
	Path   string
	Status int
}

// WriteCalls calls fn for each write that changed or may have changed OPERA Cloud (not GET,
// not the OAuth token request): answered 2xx, or no answer recorded (0: timeout or transport
// error; CallPending: sent, then the process stopped), matching f, in the order recorded.
// Failed answers (4xx, 5xx) are left out: OPERA Cloud refused them.
func (s *Store) WriteCalls(ctx context.Context, f CallFilter, fn func(WriteCall) error) error {
	if s.version < 2 {
		return nil // no HttpRequest table yet
	}
	cols := map[string]string{EntityProfile: "ProfileSrcId", EntityReservation: "ReservationSrcId", EntityBlock: "BlockSrcId"}
	q := `SELECT Id, RunId, COALESCE(ProfileSrcId, ''), COALESCE(ReservationSrcId, ''), COALESCE(BlockSrcId, ''),
		Step, CreateDateTime, RequestMethod, EndPoint, HttpResponseCode FROM HttpRequest
		WHERE RequestMethod <> 'GET' AND (HttpResponseCode BETWEEN 200 AND 299 OR HttpResponseCode IN (0, -1)) AND EndPoint NOT LIKE '%/oauth/v1/tokens'`
	var args []any
	if f.Run != "" {
		q += ` AND RunId = ?`
		args = append(args, f.Run)
	}
	var match []string // the columns the entity and record filters look at
	if f.Entity != "" {
		c, ok := cols[f.Entity]
		if !ok {
			return nil // HttpRequest does not attribute calls to this entity
		}
		match = []string{c}
		if f.Record == "" {
			q += ` AND ` + c + ` IS NOT NULL`
		}
	} else if f.Record != "" {
		match = []string{"ProfileSrcId", "ReservationSrcId", "BlockSrcId"}
	}
	if f.Record != "" {
		from, to := f.Record+"|", f.Record+"}"
		var or []string
		for _, c := range match {
			or = append(or, `(`+c+` = ? OR (`+c+` >= ? AND `+c+` < ?))`)
			args = append(args, f.Record, from, to)
		}
		q += ` AND (` + strings.Join(or, ` OR `) + `)`
	}
	q += ` ORDER BY rowid`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("job store: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c WriteCall
		var prof, resv, blk string
		if err := rows.Scan(&c.ID, &c.RunID, &prof, &resv, &blk, &c.Step, &c.Time, &c.Method, &c.Path, &c.Status); err != nil {
			return fmt.Errorf("job store: %w", err)
		}
		switch {
		case prof != "":
			c.Entity, c.SrcID = EntityProfile, prof
		case resv != "":
			c.Entity, c.SrcID = EntityReservation, resv
		case blk != "":
			c.Entity, c.SrcID = EntityBlock, blk
		}
		if err := fn(c); err != nil {
			return err
		}
	}
	return rows.Err()
}
