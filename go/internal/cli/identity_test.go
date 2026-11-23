package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// Phase 32m: the store's identity does not depend on the runs folder next to it.

// twin is a second hotel folder posting the same export to the same OPERA Cloud hotel (the
// same fake and .env), with a store of its own.
func (p *protectEnv) twin(dir string) *protectEnv {
	root := filepath.Join(p.t.TempDir(), dir)
	q := &protectEnv{t: p.t, fake: p.fake, in: p.in, store: filepath.Join(root, "runs", "store.db")}
	q.base = append([]string{}, p.base...)
	for i, a := range q.base {
		if a == "--store" {
			q.base[i+1] = q.store
		}
	}
	return q
}

func (p *protectEnv) env() string { return p.base[1] }

func (p *protectEnv) key() store.HotelKey {
	k, err := hotelKey(&globals{env: p.env()})
	if err != nil {
		p.t.Fatal(err)
	}
	return k
}

// TestMissingStoreRefusedWithoutRuns (H3): the hotel's record refuses a missing store when the
// runs folder is gone with it, and when --store names another folder; nothing is created.
func TestMissingStoreRefusedWithoutRuns(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("first post: exit %d; %s", code, stderr)
	}
	writes := p.writes()
	runs := filepath.Dir(p.store)
	if err := os.RemoveAll(runs); err != nil { // runs/ moved or deleted, store and backups with it
		t.Fatal(err)
	}
	code, stderr := p.post()
	if code != exitError || !strings.Contains(stderr, store.ErrMissing.Error()) || !strings.Contains(stderr, "has posted before") || p.writes() != writes {
		t.Fatalf("missing store without runs: exit %d, %d new writes; %s", code, p.writes()-writes, stderr)
	}
	if _, err := os.Stat(p.store); err == nil {
		t.Fatal("the refused post created a store")
	}
	// Another folder named by --store: refused the same way.
	q := p.twin("elsewhere")
	if code, stderr := q.post(); code != exitError || !strings.Contains(stderr, store.ErrMissing.Error()) || p.writes() != writes {
		t.Fatalf("--store elsewhere: exit %d; %s", code, stderr)
	}
	// A new store on purpose is the way out; the next post goes on with it.
	if code, stderr := p.post("--new-store", "AJM"); code != exitOK {
		t.Fatalf("--new-store: exit %d; %s", code, stderr)
	}
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("post after --new-store: exit %d; %s", code, stderr)
	}
}

// TestOtherStoreSameHotelRefused (H3, H7): a store that is not the one that posted to the
// hotel last is refused before anything is sent: another used store, and a copy of the hotel
// folder once the other copy posted. --adopt-store makes it the hotel's; the same store moved
// to another path posts on.
func TestOtherStoreSameHotelRefused(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("first post: exit %d; %s", code, stderr)
	}
	writes := p.writes()

	// Another used store (a job, no ID: what an older build or another folder holds).
	q := p.twin("other")
	st, err := store.Open(q.store)
	if err != nil {
		t.Fatal(err)
	}
	st.Enqueue(context.Background(), "profile", "1", "create", "a.xml", "h")
	st.Close()
	code, stderr := q.post()
	if code != exitError || !strings.Contains(stderr, store.ErrOtherStore.Error()) || !strings.Contains(stderr, p.store) ||
		!strings.Contains(stderr, "--adopt-store") || p.writes() != writes {
		t.Fatalf("other store: exit %d, %d new writes; %s", code, p.writes()-writes, stderr)
	}
	if code, stderr = q.post("--adopt-store"); code != exitOK || !strings.Contains(stderr, "--adopt-store") {
		t.Fatalf("--adopt-store: exit %d; %s", code, stderr)
	}
	// Now the first store is the other one.
	if code, stderr = p.post(); code != exitError || !strings.Contains(stderr, store.ErrOtherStore.Error()) {
		t.Fatalf("first store after the adopt: exit %d; %s", code, stderr)
	}

	// A copy of q's folder has the same ID: both post until one of them does.
	c := p.twin("copy")
	if err := os.CopyFS(filepath.Dir(c.store), os.DirFS(filepath.Dir(q.store))); err != nil { // the whole runs folder
		t.Fatal(err)
	}
	if code, stderr = c.post(); code != exitOK {
		t.Fatalf("copy before the original posted again: exit %d; %s", code, stderr)
	}
	if code, stderr = q.post(); code != exitError || !strings.Contains(stderr, "a copy of this job store") {
		t.Fatalf("original after the copy posted: exit %d; %s", code, stderr)
	}

	// The hotel's store moved to another folder posts on.
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(filepath.Dir(filepath.Dir(c.store)), moved); err != nil {
		t.Fatal(err)
	}
	m := p.twin("unused")
	m.store = filepath.Join(moved, "runs", "store.db")
	for i, a := range m.base {
		if a == "--store" {
			m.base[i+1] = m.store
		}
	}
	if code, stderr = m.post(); code != exitOK {
		t.Fatalf("moved store: exit %d; %s", code, stderr)
	}
	// The record names the store's new place.
	if rec, ok, _ := store.LoadHotel(p.key()); !ok || rec.Store != m.store {
		t.Errorf("record after the move: %+v", rec)
	}
}

// TestHotelPostLock (H7): while a post to the hotel runs (its lock held), a post from another
// folder to the same hotel is refused before anything is sent; another hotel ID posts.
func TestHotelPostLock(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	release, err := store.HotelLock(p.key())
	if err != nil {
		t.Fatal(err)
	}
	q := p.twin("copy")
	code, stderr := q.post()
	if code != exitError || !strings.Contains(stderr, store.ErrHotelBusy.Error()) || p.writes() != 0 {
		t.Fatalf("second post to the hotel: exit %d, %d writes; %s", code, p.writes(), stderr)
	}
	if _, err := os.Stat(q.store); err == nil {
		t.Error("the refused post created a store")
	}
	// Utility and update posts take the same lock.
	if _, _, _, err := openLivePostStore(context.Background(), &globals{env: q.env(), store: q.store}, storeFlags{}, io.Discard); !errors.Is(err, store.ErrHotelBusy) {
		t.Errorf("utility/update store open while the hotel posts: %v", err)
	}
	// Another hotel on the same host is not held.
	other := store.HotelKey{Host: p.key().Host, Hotel: "OTHER"}
	rel2, err := store.HotelLock(other)
	if err != nil {
		t.Errorf("another hotel: %v", err)
	} else {
		rel2()
	}
	release()
	if code, stderr = q.post(); code != exitOK {
		t.Fatalf("after the lock is freed: exit %d; %s", code, stderr)
	}
}

// TestInputFailureLeavesNoHistory (H4): a first post that stops on its input (another hotel
// in the .env: the fake knows no business date for it) leaves no post.log, no run folder and no hotel record, so the next
// post is not refused as a lost store.
func TestInputFailureLeavesNoHistory(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	raw, _ := os.ReadFile(p.env())
	wrong := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(wrong, []byte(strings.Replace(string(raw), "OHIP_HOTEL_ID=AJM", "OHIP_HOTEL_ID=XYZ", 1)), 0o600)
	q := p.twin("unused")
	q.store = p.store
	q.base = append([]string{}, p.base...)
	q.base[1] = wrong
	code, stderr := q.post()
	if code != exitError || !strings.Contains(stderr, "getBusinessDate") {
		t.Fatalf("hotel mismatch: exit %d; %s", code, stderr)
	}
	runs := filepath.Dir(p.store)
	if logs, _ := filepath.Glob(filepath.Join(runs, "*", "post.log")); len(logs) > 0 {
		t.Errorf("post.log after an input failure: %v", logs)
	}
	if dirs, _ := filepath.Glob(filepath.Join(runs, "2*")); len(dirs) > 0 {
		t.Errorf("run folder after an input failure: %v", dirs)
	}
	if store.HasPostHistory(runs) {
		t.Error("the runs folder reads as post history")
	}
	if _, ok, _ := store.LoadHotel(q.key()); ok {
		t.Error("a hotel record after an input failure")
	}
	if code, stderr = p.post(); code != exitOK {
		t.Fatalf("the next post: exit %d; %s", code, stderr)
	}
	if logs, _ := filepath.Glob(filepath.Join(runs, "*", "post.log")); len(logs) != 1 {
		t.Errorf("post.log of the real post: %v", logs)
	}
}

// TestUtilityUpdateOtherStoreRefused: a live utility or update post opens its store through
// the same identity check (phase 32m; the rest of the post's protections come with 32n).
func TestUtilityUpdateOtherStoreRefused(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("first post: exit %d; %s", code, stderr)
	}
	q := p.twin("other")
	g := &globals{env: q.env(), store: q.store}
	if _, _, _, err := openLivePostStore(context.Background(), g, storeFlags{}, io.Discard); !errors.Is(err, store.ErrMissing) {
		t.Errorf("missing store: %v", err)
	}
	st, _ := store.Open(q.store)
	st.Enqueue(context.Background(), "profile", "1", "create", "a.xml", "h")
	st.Close()
	if _, _, _, err := openLivePostStore(context.Background(), g, storeFlags{}, io.Discard); !errors.Is(err, store.ErrOtherStore) {
		t.Errorf("other store: %v", err)
	}
	st, _, release, err := openLivePostStore(context.Background(), g, storeFlags{adopt: true}, io.Discard)
	if err != nil {
		t.Fatalf("adopted: %v", err)
	}
	st.Close()
	release()
	// The hotel's own store opens.
	st, _, release, err = openLivePostStore(context.Background(), &globals{env: p.env(), store: p.store}, storeFlags{}, io.Discard)
	if err != nil {
		t.Fatalf("the hotel's store: %v", err)
	}
	st.Close()
	release()
}
