package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/store"
)

// storeFlags are the three flags of a live post that deal with the job store's place and
// condition (phase 32e).
type storeFlags struct {
	acceptSync bool   // --accept-sync-folder: the store may stay on a network drive or in a sync folder
	restore    bool   // --restore-store: put the newest backup in place of a missing, damaged or blank store
	newStore   string // --new-store <hotel code>: start an empty store in place of a missing, damaged or blank one
}

// openForPost opens the job store of a live post after its checks (phase 32e), before anything
// is written to it or sent:
//   - a store on a network drive or in a sync folder is refused unless accepted;
//   - a missing store of a hotel that has posted before is refused, and so is a blank one
//     (no job, no run: what an older build or another command left in place of a lost one);
//   - the open store gets PRAGMA quick_check on its own connection (lock held, log replayed),
//     and a damaged one is refused naming the newest backup.
//
// --restore-store and --new-store are the two ways out of the last three; each is announced
// on stderr, and each is refused when the store is fine.
func openForPost(ctx context.Context, path, hotel string, f storeFlags, stderr io.Writer) (*store.Store, error) {
	if why := fsutil.SyncOrNetwork(path); why != "" {
		if !f.acceptSync {
			return nil, fmt.Errorf("the job store %s is %s: a sync client or a network drive can copy or lock a SQLite store while it is written, and a damaged store posts records twice; move the hotel folder to a local drive, or confirm with --accept-sync-folder", path, why)
		}
		fmt.Fprintf(stderr, "warning: the job store is %s (accepted with --accept-sync-folder)\n", why)
	}
	if f.restore && f.newStore != "" {
		return nil, errors.New("--restore-store and --new-store cannot be used together")
	}
	if f.newStore != "" && !strings.EqualFold(strings.TrimSpace(f.newStore), hotel) {
		return nil, fmt.Errorf("--new-store takes the hotel code %s of this run", hotel)
	}
	replace := func() error {
		if f.restore {
			b, err := store.Restore(path)
			if err == nil {
				fmt.Fprintf(stderr, "warning: the job store was restored from %s: records posted after that backup are not in it; the next post searches OPERA Cloud before it creates them\n", b)
			}
			return err
		}
		err := store.StartNew(path)
		if err == nil {
			fmt.Fprintln(stderr, "warning: a new empty job store was started; records posted before are not in it")
		}
		return err
	}
	wantReplace := f.restore || f.newStore != ""

	_, statErr := os.Stat(path)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("job store: %w", statErr)
	}
	if statErr != nil { // missing
		if wantReplace {
			if err := replace(); err != nil {
				return nil, err
			}
		}
		return store.Open(path) // refuses a missing store of a hotel with post history
	}

	st, err := store.Open(path)
	if err == nil {
		err = st.QuickCheck(ctx)
		if err != nil {
			st.Close()
			st = nil
		}
	}
	if err == nil {
		blank, berr := st.Blank(ctx)
		switch {
		case berr != nil:
			st.Close()
			return nil, fmt.Errorf("job store: %w", berr)
		case blank && f.newStore != "":
			return st, nil // the blank store is the new one asked for
		case blank && store.HasPostHistory(filepath.Dir(path)):
			st.Close()
			st, err = nil, store.MissingError(path)
		case wantReplace:
			st.Close()
			return nil, fmt.Errorf("the job store %s passes its check and holds the earlier posts; nothing to restore or replace", path)
		default:
			return st, nil
		}
	}
	// Damaged or blank: replaced only when asked; any other failure (locked, no access) stands.
	if !wantReplace || !(errors.Is(err, store.ErrCorrupt) || errors.Is(err, store.ErrMissing)) {
		return nil, err
	}
	if err := replace(); err != nil {
		return nil, err
	}
	st, err = store.Open(path)
	if err == nil {
		if err = st.QuickCheck(ctx); err != nil {
			st.Close()
			return nil, err
		}
	}
	return st, err
}
