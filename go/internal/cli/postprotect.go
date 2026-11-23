package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// storeFlags are the flags of a live post that deal with the job store's place, condition
// (phase 32e) and identity (phase 32m).
type storeFlags struct {
	acceptSync bool   // --accept-sync-folder: the store may stay on a network drive or in a sync folder
	restore    bool   // --restore-store: put the newest backup in place of a missing, damaged or blank store
	newStore   string // --new-store <hotel code>: start an empty store in place of a missing, damaged or blank one
	adopt      bool   // --adopt-store: make this (used) store the hotel's although another one posted last
}

// openForPost opens the job store of a live post after its checks (phase 32e), before anything
// is written to it or sent:
//   - a store on a network drive or in a sync folder is refused unless accepted;
//   - a missing store of a hotel that has posted before is refused, and so is a blank one
//     (no job, no run: what an older build or another command left in place of a lost one);
//   - the open store gets PRAGMA quick_check on its own connection (lock held, log replayed),
//     and a damaged one is refused naming the newest backup;
//   - the hotel's record (phase 32m, store.CheckIdentity) refuses a missing or blank store of a
//     hotel that has posted, wherever its runs folder is, and a store that is not the one that
//     posted to the hotel last (unless --adopt-store).
//
// --restore-store and --new-store are the two ways out of a missing, blank or damaged store;
// each is announced on stderr, refused when the store is fine, and counts as the user's choice
// of this store for the hotel.
func openForPost(ctx context.Context, path string, key store.HotelKey, f storeFlags, stderr io.Writer) (*store.Store, error) {
	hotel := key.Hotel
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
			if err != nil {
				return err
			}
			fmt.Fprintf(stderr, "warning: the job store was restored from %s: records posted after that backup are not in it; the next post searches OPERA Cloud before it creates them\n", b)
		} else {
			if err := store.StartNew(path); err != nil {
				return err
			}
			fmt.Fprintln(stderr, "warning: a new empty job store was started; records posted before are not in it")
		}
		// The user chose this store for the hotel (phase 32m): a post that then stops on its
		// input does not leave the hotel's record naming the old one.
		return store.Adopt(ctx, path, key)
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
		if !wantReplace {
			// Before Open creates it: the hotel's record knows a post the runs folder may not show.
			if err := store.CheckIdentity(ctx, nil, path, key, f.adopt); err != nil {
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
			// The blank store is the new one asked for, and the hotel's from now on (phase 32m).
			if err := st.Adopt(ctx, key); err != nil {
				st.Close()
				return nil, err
			}
			return st, nil
		case blank && store.HasPostHistory(filepath.Dir(path)) && !hotelsOwn(ctx, st, key):
			st.Close()
			st, err = nil, store.MissingError(path)
		case wantReplace:
			st.Close()
			return nil, fmt.Errorf("the job store %s passes its check and holds the earlier posts; nothing to restore or replace", path)
		default:
			if err := store.CheckIdentity(ctx, st, path, key, f.adopt); err != nil {
				st.Close()
				return nil, err
			}
			if f.adopt {
				fmt.Fprintf(stderr, "warning: this job store is made the store of %s (--adopt-store)\n", key)
			}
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

// hotelKey names the OPERA Cloud hotel of the .env (phase 32m), as the client does: for a
// command that opens its store before it connects.
func hotelKey(g *globals) (store.HotelKey, error) {
	cfg, _, err := config.Load(g.env)
	if err != nil {
		return store.HotelKey{}, err
	}
	return store.HotelKey{Host: ohip.HostOf(cfg.OHIPURL), Hotel: cfg.HotelID}, nil
}

// openLivePostStore opens the job store of a live utility or update post (phase 32m): the
// hotel's post lock first, then the store's identity (store.CheckIdentity: missing or blank
// while the hotel has posted, or another store than the hotel's unless adopt). release frees
// the hotel lock; the caller closes the store. The rest of openForPost (sync folder,
// quick_check, backup) comes with 32n.
func openLivePostStore(ctx context.Context, g *globals, adopt bool, stderr io.Writer) (*store.Store, store.HotelKey, func() error, error) {
	key, err := hotelKey(g)
	if err != nil {
		return nil, key, nil, err
	}
	release, err := store.HotelLock(key)
	if err != nil {
		return nil, key, nil, err
	}
	fail := func(err error) (*store.Store, store.HotelKey, func() error, error) {
		release()
		return nil, key, nil, err
	}
	if _, serr := os.Stat(g.store); errors.Is(serr, os.ErrNotExist) {
		if err := store.CheckIdentity(ctx, nil, g.store, key, adopt); err != nil {
			return fail(err)
		}
	}
	st, err := store.Open(g.store)
	if err != nil {
		return fail(err)
	}
	if err := store.CheckIdentity(ctx, st, g.store, key, adopt); err != nil {
		st.Close()
		return fail(err)
	}
	if adopt {
		fmt.Fprintf(stderr, "warning: this job store is made the store of %s (--adopt-store)\n", key)
	}
	return st, key, release, nil
}

// hotelsOwn: the blank store is the one the user started for the hotel (store.Adopt: the app's
// Start a new store), so the runs folder's history does not refuse it (phase 32m).
func hotelsOwn(ctx context.Context, st *store.Store, key store.HotelKey) bool {
	own, err := store.IsHotelStore(ctx, st, key)
	return err == nil && own
}
