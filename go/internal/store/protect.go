package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"modernc.org/sqlite"
)

// Phase 32e: store protection. The store is the only memory of what was created in OPERA Cloud
// (which has no delete), so it is checked and backed up before a live post, and a missing
// store of a hotel that has posted before is never replaced by an empty one silently.

// ErrCorrupt: the store file failed its integrity check (or is not a database at all). Only a
// definite answer of SQLite is this error; a store that could not be read for another reason
// (locked, no access) is not called damaged, so the user is never pushed to replace it.
var ErrCorrupt = errors.New("job store failed its integrity check")

// ErrMissing: there is no store (or an empty one), but the hotel has posted before.
var ErrMissing = errors.New("job store is missing")

// keepBackups is the number of backups before a post kept in runs/backup; the newest backup
// taken before a schema upgrade is kept on top of them.
const keepBackups = 5

// SQLite's primary result codes for a damaged file.
const (
	sqliteCorrupt = 11
	sqliteNotADB  = 26
)

// isCorrupt tells whether err is SQLite saying the file is damaged or no database.
func isCorrupt(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		c := se.Code() & 0xff
		return c == sqliteCorrupt || c == sqliteNotADB
	}
	return false
}

// StoreDirName is the folder that holds a hotel's job store and its own files (backups,
// audit.db) apart from the run folders (phase 34a): <hotel>/store/store.db, <hotel>/runs/<run>.
const StoreDirName = "store"

// RunsDir is the folder of the run folders that belong to the store at storePath. A store in a
// folder named "store" has its runs in the sibling "runs" folder (the hotel layout of phase
// 34a); any other store keeps its runs next to it (the CLI default runs/store.db and the
// runs/uat-* copies), as before.
func RunsDir(storePath string) string {
	dir := filepath.Dir(storePath)
	if filepath.Base(dir) == StoreDirName {
		return filepath.Join(filepath.Dir(dir), "runs")
	}
	return dir
}

// BackupDir is the folder of the store's backups, next to the store.
func BackupDir(storePath string) string { return filepath.Join(filepath.Dir(storePath), "backup") }

// Backups lists the backups of the store, newest first (by file time, so a name made before a
// schema upgrade sorts with the others).
func Backups(storePath string) []string {
	entries, err := os.ReadDir(BackupDir(storePath))
	if err != nil {
		return nil
	}
	type b struct {
		path string
		mod  time.Time
	}
	var all []b
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "store-") || !strings.HasSuffix(name, ".db") {
			continue
		}
		if info, err := e.Info(); err == nil {
			all = append(all, b{filepath.Join(BackupDir(storePath), name), info.ModTime()})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].mod.Equal(all[j].mod) {
			return all[i].mod.After(all[j].mod)
		}
		return all[i].path > all[j].path
	})
	out := make([]string, len(all))
	for i, x := range all {
		out[i] = x.path
	}
	return out
}

// LatestBackup is the newest backup of the store; "" when there is none.
func LatestBackup(storePath string) string {
	if all := Backups(storePath); len(all) > 0 {
		return all[0]
	}
	return ""
}

// QuickCheck runs PRAGMA quick_check on the open store (phase 32e). It runs on the store's own
// connection, after Open took the run lock and SQLite replayed the write-ahead log, so a store
// whose log needed recovery is never taken for a damaged one. A damaged store gives ErrCorrupt
// naming the newest backup; any other failure is returned as it is.
func (s *Store) QuickCheck(ctx context.Context) error {
	return quickCheck(ctx, s.db, s.path)
}

// checkFile runs the check on a file that has no write-ahead log of its own (a backup).
func checkFile(path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("job store: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	return quickCheck(context.Background(), db, path)
}

func quickCheck(ctx context.Context, db *sql.DB, path string) error {
	rows, err := db.QueryContext(ctx, `PRAGMA quick_check`)
	var problems []string
	if err == nil {
		for rows.Next() {
			var line string
			if err = rows.Scan(&line); err != nil {
				break
			}
			if line != "ok" {
				problems = append(problems, line)
			}
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
	}
	if err != nil && !isCorrupt(err) {
		return fmt.Errorf("job store %s could not be checked: %w", path, err)
	}
	if err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) == 0 {
		return nil
	}
	return CorruptError(path, strings.Join(problems, "; "))
}

// CorruptError is the refusal for a damaged store; detail is SQLite's own words.
func CorruptError(storePath, detail string) error {
	if p := strings.Split(detail, "; "); len(p) > 3 {
		detail = strings.Join(p[:3], "; ") + fmt.Sprintf("; and %d more", len(p)-3)
	}
	return fmt.Errorf("%w: %s: %s; %s", ErrCorrupt, storePath, detail, restoreHint(storePath))
}

func restoreHint(storePath string) string {
	if b := LatestBackup(storePath); b != "" {
		return "the newest backup is " + b + " (post --restore-store, or Restore latest backup in Step 5)"
	}
	return "there is no backup"
}

// MissingError is the refusal for a missing (or empty) store of a hotel with post history.
func MissingError(storePath string) error {
	return fmt.Errorf("%w: %s, but this hotel has posted before; a new empty store would post every record again: %s; or start a new store on purpose (post --new-store <hotel code>)",
		ErrMissing, storePath, restoreHint(storePath))
}

// Backup writes a consistent copy of the store to runs/backup/<name>.db (VACUUM INTO a
// temporary file, synced, then renamed, so a half copy is never taken for a backup) and keeps
// the newest five backups. It returns the path.
func (s *Store) Backup(name string) (string, error) {
	if s.path == "" {
		return "", errors.New("job store backup: the store has no file")
	}
	dir := BackupDir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("job store backup: %w", err)
	}
	// A copy cut off by a killed process stays as a temporary file; it is no backup.
	if left, _ := filepath.Glob(filepath.Join(dir, ".store-*.tmp")); len(left) > 0 {
		for _, f := range left {
			os.Remove(f)
		}
	}
	final := filepath.Join(dir, name+".db")
	tmp := filepath.Join(dir, "."+name+".tmp")
	os.Remove(tmp)
	defer os.Remove(tmp)
	lit := strings.ReplaceAll(filepath.ToSlash(tmp), "'", "''")
	if _, err := s.db.ExecContext(context.Background(), "VACUUM INTO '"+lit+"'"); err != nil {
		return "", fmt.Errorf("job store backup: %w", err)
	}
	if err := syncFile(tmp); err != nil {
		return "", fmt.Errorf("job store backup: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return "", fmt.Errorf("job store backup: %w", err)
	}
	pruneBackups(s.path)
	return final, nil
}

// pruneBackups keeps the newest keepBackups backups, plus the newest one taken before a schema
// upgrade (the last copy an older tool can read).
func pruneBackups(storePath string) {
	kept, upgrade := 0, false
	for _, b := range Backups(storePath) {
		if strings.Contains(filepath.Base(b), "-before-v") && !upgrade {
			upgrade = true
			continue
		}
		if kept < keepBackups {
			kept++
			continue
		}
		os.Remove(b)
	}
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// HasJobs tells whether the store holds any job: an empty store has nothing worth a backup,
// and a run of first attempts must not push the good backups out.
func (s *Store) HasJobs(ctx context.Context) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM jobs)`).Scan(&has)
	return has, err
}

// Blank tells whether the store has neither a job nor a posting run: a store just created, as
// an older build (or another command) made in place of a lost one. Only post, utility post and
// update post runs count (phase 32m, review H5): a monitor, resolve or import run writes to the
// store but posts nothing, so it must not make a blank, lost store look used.
func (s *Store) Blank(ctx context.Context) (bool, error) {
	var blank bool
	err := s.db.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM jobs) AND NOT EXISTS (SELECT 1 FROM runs WHERE `+postRunModes+`)`).Scan(&blank)
	return blank, err
}

// postRunModes is the SQL condition of a run that posts to OPERA Cloud (StartRun's mode).
const postRunModes = `mode = 'post' OR mode LIKE 'utility %' OR mode LIKE 'update %'`

// Checkpoint moves the write-ahead log into the store file and empties it, so the file alone
// holds everything (a copied or synced store.db is complete). It waits (busy_timeout) for
// readers of an older snapshot, so it is called after a run, not on every Close.
func (s *Store) Checkpoint() error {
	if s.readOnly {
		return nil
	}
	_, err := s.db.ExecContext(context.Background(), `PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// moveAside renames the store and its WAL files to <name>.aside-<stamp>, never deleting them,
// all or nothing: the log files go first and every rename done is undone when one fails (a
// file held by another process), so a store is never left without its log or a new store
// with an old log. Nothing happens to files that do not exist.
func moveAside(path string) error {
	stamp := time.Now().Format("20060102-150405")
	var done [][2]string
	for _, ext := range []string{"-wal", "-shm", ""} {
		from, to := path+ext, path+".aside-"+stamp+ext
		if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.Rename(from, to); err != nil {
			for i := len(done) - 1; i >= 0; i-- {
				os.Rename(done[i][1], done[i][0])
			}
			return fmt.Errorf("job store: %s is in use (close the other run or the report), nothing was changed: %w", from, err)
		}
		done = append(done, [2]string{from, to})
	}
	return nil
}

// noSidecars refuses when a log file of the old store is still there: SQLite would replay it
// onto the file put in its place.
func noSidecars(path string) error {
	for _, ext := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + ext); err == nil {
			return fmt.Errorf("job store: %s is still there; it would be applied to the new store", path+ext)
		}
	}
	return nil
}

// Restore puts the newest backup in place of the store (missing, damaged or blank); the old
// store is set aside as store.db.aside-<time>, never deleted. It holds the run lock, so no run
// is using the store meanwhile, and refuses a backup that fails its own check. It returns the
// backup used.
func Restore(storePath string) (string, error) {
	backup := LatestBackup(storePath)
	if backup == "" {
		return "", fmt.Errorf("job store: there is no backup in %s", BackupDir(storePath))
	}
	if err := checkFile(backup); err != nil {
		return "", fmt.Errorf("job store: the newest backup is not usable: %w", err)
	}
	unlock, err := runLock(storePath)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := moveAside(storePath); err != nil {
		return "", err
	}
	tmp := storePath + ".restore.tmp"
	defer os.Remove(tmp)
	if err := copyFile(backup, tmp); err != nil {
		return "", fmt.Errorf("job store: restoring %s: %w", backup, err)
	}
	if err := noSidecars(storePath); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, storePath); err != nil {
		return "", fmt.Errorf("job store: restoring %s: %w", backup, err)
	}
	return backup, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// StartNew creates an empty store in place of a missing, damaged or blank one (the old file is
// set aside, see Restore). The caller has made the user confirm with the hotel code.
func StartNew(storePath string) error {
	// The runs folder may be gone with the store (phase 32m: the hotel's record still refuses).
	if err := os.MkdirAll(filepath.Dir(storePath), 0o755); err != nil {
		return fmt.Errorf("job store: %w", err)
	}
	unlock, err := runLock(storePath)
	if err != nil {
		return err
	}
	err = moveAside(storePath)
	if err == nil {
		err = noSidecars(storePath)
	}
	unlock() // openNew takes the lock itself
	if err != nil {
		return err
	}
	st, err := openNew(storePath)
	if err != nil {
		return err
	}
	return st.Close()
}

// HasPostHistory tells whether the runs folder holds a live post (phase 32e): a dry run,
// validate or report folder is not a post. A folder with post.log is one (32d writes it for
// live posts only); the others are read for a summary.json with mode "post" (posts before 32d,
// utility and update posts; an interrupted post counts, recovery writes that mode too). It
// stops at the first one found.
func HasPostHistory(runsDir string) bool {
	if logs, _ := filepath.Glob(filepath.Join(runsDir, "*", "post.log")); len(logs) > 0 {
		return true
	}
	files, _ := filepath.Glob(filepath.Join(runsDir, "*", "summary.json"))
	for _, f := range files {
		if postSummary(f) {
			return true
		}
	}
	return false
}

// postSummary reads the summary's mode without decoding the rest (a dry run's summary can be
// large): the keys are written in sorted order and mode is a top-level string.
func postSummary(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false
		}
		if key == "mode" {
			var mode string
			return dec.Decode(&mode) == nil && mode == "post"
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return false
		}
	}
	return false
}
