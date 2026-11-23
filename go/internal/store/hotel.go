package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Phase 32m (review H3, H4, H5, H7): the store's identity no longer depends on the runs folder
// next to it. Each store gets its own ID (table meta) at its first post, and the hotel keeps a
// record outside the hotel folder, in the user's config folder, keyed by the OHIP host and the
// hotel ID: which store posted to it last. A post whose store is missing or blank while the
// record says the hotel has posted, or whose store is not the one in the record, is refused;
// a hotel-wide lock lets one store post to a hotel at a time, whichever folder it is in.
//
// The record and the lock are per user of the PC: another Windows user or another PC has its
// own (said in the build plan's Done note).

// migrationV14 adds the store's own ID. IF NOT EXISTS: a store set back to an older version
// (tests do that) keeps its table.
const migrationV14 = `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`

// ErrOtherStore: the hotel's record names another job store than the one of this post.
var ErrOtherStore = errors.New("another job store posts to this hotel")

// ErrHotelBusy: a post from another store (or another copy of the hotel folder) to the same
// OPERA Cloud hotel is running.
var ErrHotelBusy = errors.New("another post to this hotel is running")

// StateDirEnv overrides the folder of the hotel records and locks (tests, a portable setup).
const StateDirEnv = "OXI2OHIP_STATE_DIR"

// StateDir is the folder of the hotel records: $OXI2OHIP_STATE_DIR, else <user config>/oxi2ohip
// (next to the licence's seen file).
func StateDir() (string, error) {
	if d := strings.TrimSpace(os.Getenv(StateDirEnv)); d != "" {
		return d, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("hotel record: %w", err)
	}
	return filepath.Join(dir, "oxi2ohip"), nil
}

// HotelKey names one OPERA Cloud hotel: the OHIP host (with its port, if any) and the hotel ID.
type HotelKey struct{ Host, Hotel string }

func (k HotelKey) String() string { return fmt.Sprintf("hotel %s on %s", k.Hotel, k.Host) }

// files is the record and the lock of the hotel. Names keep letters, digits, '.', '-' and '_'
// only (a ':' of a port is not allowed in a Windows file name).
func (k HotelKey) files() (record, lock string, err error) {
	host, hotel := safeName(strings.ToLower(k.Host)), safeName(strings.ToUpper(k.Hotel))
	if host == "" || hotel == "" {
		return "", "", fmt.Errorf("hotel record: no host or hotel ID (%q, %q)", k.Host, k.Hotel)
	}
	dir, err := StateDir()
	if err != nil {
		return "", "", err
	}
	base := filepath.Join(dir, "hotels", host, hotel)
	return base + ".json", base + ".lock", nil
}

func safeName(s string) string {
	s = strings.TrimSpace(s)
	b := []byte(s)
	for i, c := range b {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_'
		if !ok {
			b[i] = '_'
		}
	}
	return strings.Trim(string(b), ".")
}

// HotelRecord is what the tool remembers of a hotel's posts.
type HotelRecord struct {
	StoreID  string `json:"storeId"`  // the ID of the store that posted last
	Store    string `json:"store"`    // its path then (absolute)
	LastPost string `json:"lastPost"` // RFC 3339
	Run      string `json:"run"`      // that post's run ID
}

// LoadHotel reads the hotel's record; ok is false when the hotel has none (never posted with
// this build). An unreadable record is an error: a post never goes on without its check.
func LoadHotel(k HotelKey) (rec HotelRecord, ok bool, err error) {
	path, _, err := k.files()
	if err != nil {
		return rec, false, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return rec, false, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &rec)
	}
	if err != nil {
		return rec, false, fmt.Errorf("hotel record %s: %w", path, err)
	}
	return rec, true, nil
}

// SaveHotel writes the hotel's record (a temporary file, synced, then renamed: never half).
func SaveHotel(k HotelKey, rec HotelRecord) error {
	path, _, err := k.files()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("hotel record: %w", err)
	}
	b, _ := json.MarshalIndent(rec, "", "  ")
	tmp := path + ".tmp"
	err = os.WriteFile(tmp, append(b, '\n'), 0o600)
	if err == nil {
		err = syncFile(tmp)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("hotel record: %w", err)
	}
	return nil
}

// HotelLock takes the hotel's post lock until release: one post (post, utility post, update
// post) to an OPERA Cloud hotel at a time, whichever store or folder it posts from (H7). The
// OS frees it when the process ends.
func HotelLock(k HotelKey) (release func() error, err error) {
	_, path, err := k.files()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("hotel lock: %w", err)
	}
	f, err := lockFile(path)
	if errors.Is(err, errHeld) {
		from := ""
		if rec, ok, _ := LoadHotel(k); ok && rec.Store != "" {
			from = "; the last post started from " + rec.Store
		}
		return nil, fmt.Errorf("%w: %s (lock %s)%s: wait for it to finish", ErrHotelBusy, k, path, from)
	}
	if err != nil {
		return nil, fmt.Errorf("hotel lock %s: %w", path, err)
	}
	return f.Close, nil
}

// ID is the store's own ID; "" before its first post (or in a store older than version 14).
func (s *Store) ID(ctx context.Context) (string, error) {
	if s.version < 14 {
		return "", nil // a read-only store of an older version has no table meta
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'store_id'`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("job store ID: %w", err)
	}
	return id, nil
}

// EnsureID gives the store its ID when it has none, and returns it.
func (s *Store) EnsureID(ctx context.Context) (string, error) {
	if s.readOnly {
		return "", errors.New("job store is read-only")
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("job store ID: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('store_id', ?) ON CONFLICT (key) DO NOTHING`, hex.EncodeToString(b[:])); err != nil {
		return "", fmt.Errorf("job store ID: %w", err)
	}
	return s.ID(ctx)
}

// CheckIdentity refuses a store that must not post to the hotel k, before anything is written
// to it or sent (st nil: there is no store file). With no record (a hotel that never posted
// with this build) anything goes: its first post writes the record.
//   - a missing or blank store while the record says the hotel has posted: ErrMissing (posting
//     with it would create every record again; --restore-store and --new-store are the ways out,
//     and the caller does not call this after them);
//   - a store that is not the one in the record (another ID, a used store with none, or a copy
//     with the same ID that lacks the record's last run because the other copy posted since):
//     ErrOtherStore, unless adopt (the user made this store the hotel's: --adopt-store, or
//     "Use this store" in the app). A blank store is never adopted.
//
// The same store at another path (a moved hotel folder) passes: its ID is its identity.
func CheckIdentity(ctx context.Context, st *Store, storePath string, k HotelKey, adopt bool) error {
	rec, ok, err := LoadHotel(k)
	if err != nil || !ok {
		return err
	}
	id := ""
	if st != nil {
		if id, err = st.ID(ctx); err != nil {
			return err
		}
	}
	if own, err := st.isHotels(ctx, rec, id); err != nil || own {
		return err
	}
	blank := st == nil
	if st != nil {
		if blank, err = st.Blank(ctx); err != nil {
			return fmt.Errorf("job store: %w", err)
		}
	}
	if blank {
		return fmt.Errorf("%w: %s, but %s has posted before (last from the job store %s, run %s, %s); a new empty store would post every record again: post with that store (--store), %s; or start a new store on purpose (post --new-store <hotel code>)",
			ErrMissing, storePath, k, rec.Store, rec.Run, rec.LastPost, restoreHint(storePath))
	}
	if adopt {
		return nil
	}
	if id != "" && id == rec.StoreID {
		return fmt.Errorf("%w: %s last posted from a copy of this job store, %s (run %s, %s), which this store at %s does not hold; two copies posting to one hotel create records twice: post with that store (--store), or make this copy the hotel's on purpose (--adopt-store, or Use this store in Step 5)",
			ErrOtherStore, k, rec.Store, rec.Run, rec.LastPost, storePath)
	}
	return fmt.Errorf("%w: %s last posted from the job store %s (run %s, %s), not from %s; two stores posting to one hotel create every record twice: post with that store (--store), or make this store the hotel's on purpose (--adopt-store, or Use this store in Step 5)",
		ErrOtherStore, k, rec.Store, rec.Run, rec.LastPost, storePath)
}

// Adopt makes the store at path the hotel's (the user chose it: --restore-store, --new-store,
// or the app's Restore, Start a new store and Use this store): the store gets its ID and the
// record names it with its last posting run, so the next post's CheckIdentity passes. It holds
// the store's run lock while it writes; the caller holds the hotel lock or runs before a post.
func Adopt(ctx context.Context, path string, k HotelKey) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("job store: %w", err)
	}
	st, err := openNew(path) // the store is there: Restore or StartNew made it, or it is in use
	if err != nil {
		return err
	}
	defer st.Close()
	return st.Adopt(ctx, k)
}

// Adopt is the package's Adopt on an open (writable) store.
func (s *Store) Adopt(ctx context.Context, k HotelKey) error {
	id, err := s.EnsureID(ctx)
	if err != nil {
		return err
	}
	run, err := s.LastPostRun(ctx)
	if err != nil {
		return err
	}
	return s.NoteHotel(k, id, run)
}

// IsHotelStore tells whether st is the store the hotel's record names (see isHotels); false
// when the hotel has no record.
func IsHotelStore(ctx context.Context, st *Store, k HotelKey) (bool, error) {
	rec, ok, err := LoadHotel(k)
	if err != nil || !ok {
		return false, err
	}
	id, err := st.ID(ctx)
	if err != nil {
		return false, err
	}
	return st.isHotels(ctx, rec, id)
}

// isHotels: the hotel's own store has the record's ID and holds the record's last run. A copy of
// the hotel folder has the same ID but lacks the other copy's later run; a post that stopped
// between its run row and the record still has the record's run. A store started new or
// restored on purpose (Adopt) has the record's ID and holds its run (none when new), blank or
// not.
func (s *Store) isHotels(ctx context.Context, rec HotelRecord, id string) (bool, error) {
	if s == nil || id == "" || id != rec.StoreID {
		return false, nil
	}
	return s.hasRun(ctx, rec.Run)
}

// hasRun tells whether the store holds the run (an empty run: a record without one, yes).
func (s *Store) hasRun(ctx context.Context, run string) (bool, error) {
	if run == "" {
		return true, nil
	}
	var has bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE id = ?)`, run).Scan(&has); err != nil {
		return false, fmt.Errorf("job store: %w", err)
	}
	return has, nil
}

// LastPostRun is the newest run of the store that posted ("" when none): what the hotel's
// record names when the store is adopted.
func (s *Store) LastPostRun(ctx context.Context) (string, error) {
	var run sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT id FROM runs WHERE `+postRunModes+` ORDER BY started DESC, id DESC LIMIT 1`).Scan(&run)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("job store: %w", err)
	}
	return run.String, nil
}

// StartPostRun starts a run that posts to the hotel k (mode "post", "utility <kind>" or
// "update <action>"): the store gets its ID, the run its row, then the hotel's record names
// this store. In that order: a record naming a store without a posting run would make that
// store look lost. A record that cannot be written stops the post before its first write.
func (s *Store) StartPostRun(ctx context.Context, k HotelKey, run, mode string) error {
	id, err := s.EnsureID(ctx)
	if err != nil {
		return err
	}
	if err := s.StartRun(ctx, run, mode); err != nil {
		return err
	}
	return s.NoteHotel(k, id, run)
}

// NoteHotel writes the hotel's record naming this store (id) and run.
func (s *Store) NoteHotel(k HotelKey, id, run string) error {
	abs, err := filepath.Abs(s.path)
	if err != nil {
		abs = s.path
	}
	return SaveHotel(k, HotelRecord{StoreID: id, Store: abs, LastPost: time.Now().Format(time.RFC3339), Run: run})
}
