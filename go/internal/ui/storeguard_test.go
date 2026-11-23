package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

// makeStore puts a real, empty job store at path (replacing any file there), as a post
// leaves one.
func makeStore(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		return
	}
	if err := store.StartNew(path); err != nil { // Open refuses where the runs show a post
		t.Fatal(err)
	}
}

// replaceStore swaps a placeholder file for a real store.
func replaceStore(t *testing.T, path string) {
	t.Helper()
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		os.Remove(f)
	}
	makeStore(t, path)
}

func storeApp(t *testing.T) (*App, *fakeCLI, string) {
	a, f, root := testApp(t)
	a.hotel = &Hotel{HotelID: "HRSSG"}
	return a, f, filepath.Join(root, "runs", "store.db")
}

// TestMissingStoreGate (phase 32e): no store is fine for a hotel that never posted, closes the
// gate once the app's lastPost or a post's summary.json says it has, and opens again when the
// store is back. A dry run's folder is not history.
func TestMissingStoreGate(t *testing.T) {
	a, _, path := storeApp(t)
	root := filepath.Dir(filepath.Dir(path))
	os.MkdirAll(filepath.Join(root, "runs", "20261101-100000"), 0o755)
	os.WriteFile(filepath.Join(root, "runs", "20261101-100000", "summary.json"), []byte(`{"mode":"dry-run"}`), 0o644)
	if g := a.PostGate("in"); g.Store != "" {
		t.Fatalf("a hotel that never posted: %+v", g)
	}

	a.mu.Lock()
	a.lastPost[a.abs("in")] = "somewhere"
	a.mu.Unlock()
	g := a.PostGate("in")
	if g.Store != storeMissing || !strings.Contains(g.Reason, "posted before") {
		t.Fatalf("lastPost set, no store: %+v", g)
	}
	a.mu.Lock()
	delete(a.lastPost, a.abs("in"))
	a.mu.Unlock()
	os.MkdirAll(filepath.Join(root, "runs", "20261102-100000"), 0o755)
	os.WriteFile(filepath.Join(root, "runs", "20261102-100000", "summary.json"), []byte(`{"mode":"post"}`), 0o644)
	if g := a.PostGate("in"); g.Store != storeMissing {
		t.Fatalf("a post's summary.json, no store: %+v", g)
	}
	makeStore(t, path)
	if g := a.PostGate("in"); g.Store != "" {
		t.Errorf("the store is back: %+v", g)
	}
}

// TestRestoreOrStartNewStore: the two ways out of a missing or damaged store. Restore puts the
// newest backup back; Start new needs the hotel code; neither works on a good store.
func TestRestoreOrStartNewStore(t *testing.T) {
	a, _, path := storeApp(t)
	a.mu.Lock()
	a.lastPost[a.abs("in")] = "somewhere"
	a.mu.Unlock()

	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enqueue(context.Background(), store.EntityProfile, "P1", store.StepCreate, "a.xml", "h"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Backup("store-20261101-100000"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := a.RestoreStore(); err == nil {
		t.Fatal("restored over a good store")
	}
	if err := a.StartNewStore("HRSSG"); err == nil {
		t.Fatal("started a new store over a good store")
	}

	os.WriteFile(path, []byte("this is not a database, though it is long enough to have a header"), 0o644)
	if g := a.PostGate("in"); g.Store != "" {
		t.Fatalf("the gate read the whole store (phase 32a: only the post checks it): %+v", g)
	}
	// The post refuses it (its own quick_check); Step 5 then offers the way out.
	a.notePostRefusal(Result{ExitCode: 2, Log: []string{"post: " + store.CorruptError(path, "file is not a database").Error()}})
	g := a.PostGate("in")
	if g.Store != storeCorrupt || g.Backup != "store-20261101-100000.db" {
		t.Fatalf("damaged store: %+v", g)
	}
	if err := a.StartNewStore("WRONG"); err == nil || !strings.Contains(err.Error(), "type the hotel code HRSSG") {
		t.Errorf("wrong hotel code: %v", err)
	}
	b, err := a.RestoreStore()
	if err != nil || b != "store-20261101-100000.db" {
		t.Fatalf("restore: %q %v", b, err)
	}
	if g := a.PostGate("in"); g.Store != "" {
		t.Errorf("after the restore: %+v", g)
	}
	ro, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if has, _ := ro.HasJobs(context.Background()); !has {
		t.Errorf("the restored store holds no job")
	}
	ro.Close()

	os.Remove(path)
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	if g := a.PostGate("in"); g.Store != storeMissing {
		t.Fatalf("store removed: %+v", g)
	}
	if err := a.StartNewStore(" hrssg "); err != nil {
		t.Fatal(err)
	}
	if g := a.PostGate("in"); g.Store != "" {
		t.Errorf("after a new store: %+v", g)
	}
}

// TestSyncFolderGate: a store in a sync client's folder closes the gate until the user
// confirms; the confirmation is passed to the post as --accept-sync-folder.
func TestSyncFolderGate(t *testing.T) {
	a, f, root := storeApp(t)
	a.paths.Store = filepath.Join(root, "OneDrive - Test", "runs", "store.db")
	os.MkdirAll(store.RunsDir(a.paths.Store), 0o755) // Validate writes its file in the runs folder
	if g := a.PostGate("in"); g.Store != storeSync || !strings.Contains(g.Reason, "OneDrive") {
		t.Fatalf("sync folder: %+v", g)
	}
	if err := a.AcceptSyncFolder(); err != nil {
		t.Fatal(err)
	}
	if g := a.PostGate("in"); g.Store != "" {
		t.Fatalf("accepted: %+v", g)
	}
	a.Validate("in", false, false, false)
	f.errors = 0
	a.DryRun("in", PostChoice{})
	if _, err := a.livePost(context.Background(), "in", PostChoice{}, []string{"--limit", "1"}); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	var live bool
	for _, x := range last {
		live = live || x == "--accept-sync-folder"
	}
	if !live {
		t.Errorf("the post did not get --accept-sync-folder: %v", last)
	}
}

// TestRefusalForgottenWhenStoreChanges: a refusal stands only for the file it was made on; a
// store put back by hand opens the gate again.
func TestRefusalForgottenWhenStoreChanges(t *testing.T) {
	a, _, path := storeApp(t)
	makeStore(t, path)
	a.notePostRefusal(Result{ExitCode: 2, Log: []string{"post: " + store.MissingError(path).Error()}})
	if g := a.PostGate("in"); g.Store != storeMissing {
		t.Fatalf("blank store refused by the post: %+v", g)
	}
	os.WriteFile(path, []byte("another file"), 0o644)
	if g := a.PostGate("in"); g.Store != "" {
		t.Errorf("a changed store keeps the old refusal: %+v", g)
	}
}

// TestOtherStoreGateAndAdopt (phase 32m): the hotel's record, not the runs folder, closes the
// gate when another store posted to the OPERA Cloud hotel last ("Use this store" with the hotel
// code), and when the store is missing; Start a new store makes the new store the hotel's.
func TestOtherStoreGateAndAdopt(t *testing.T) {
	t.Setenv(store.StateDirEnv, t.TempDir())
	ctx := context.Background()
	a, _, path := storeApp(t)
	a.mu.Lock()
	env := a.abs(a.paths.Env)
	a.mu.Unlock()
	os.WriteFile(env, []byte("OHIP_URL=https://x.oc-test.com\nOHIP_HOTEL_ID=HRSSG\n"), 0o600)
	key := store.HotelKey{Host: "x.oc-test.com", Hotel: "HRSSG"}

	// Another folder's store posted to the hotel; this folder's store is used too.
	otherPath := filepath.Join(t.TempDir(), "runs", "store.db")
	o, err := store.Open(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.StartPostRun(ctx, key, "20261101-100000", "post"); err != nil {
		t.Fatal(err)
	}
	o.Close()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.Enqueue(ctx, store.EntityProfile, "P1", store.StepCreate, "a.xml", "h")
	st.Close()
	g := a.PostGate("in")
	if g.Store != storeOther || !strings.Contains(g.Reason, otherPath) {
		t.Fatalf("other store: %+v", g)
	}
	if err := a.AdoptStore("WRONG"); err == nil || !strings.Contains(err.Error(), "type the hotel code HRSSG") {
		t.Errorf("wrong hotel code: %v", err)
	}
	if err := a.AdoptStore(" hrssg "); err != nil {
		t.Fatal(err)
	}
	if g := a.PostGate("in"); g.Store != "" {
		t.Fatalf("after Use this store: %+v", g)
	}
	if rec, ok, _ := store.LoadHotel(key); !ok || rec.Store != path {
		t.Errorf("record after the adopt: %+v (want %s)", rec, path)
	}
	if err := a.AdoptStore("HRSSG"); err == nil {
		t.Error("adopted a store that is already the hotel's")
	}

	// The store is lost, runs folder and all: the record still says the hotel has posted.
	os.RemoveAll(filepath.Dir(path))
	if g := a.PostGate("in"); g.Store != storeMissing || !strings.Contains(g.Reason, "posted before") {
		t.Fatalf("missing store with a record: %+v", g)
	}
	if err := a.StartNewStore("HRSSG"); err != nil {
		t.Fatal(err)
	}
	if g := a.PostGate("in"); g.Store != "" {
		t.Errorf("after a new store: %+v", g)
	}
}

// TestUtilityUpdateGateStoreProblem (phase 32n, review H6): a store problem closes the utility
// and update posts as it closes the main post: UtilityPostReady and the overview card are
// closed, both posts are refused with the reason before any command runs, and the checks stay
// valid so the posts open again once the store is back. An accepted sync folder is passed on.
func TestUtilityUpdateGateStoreProblem(t *testing.T) {
	a, f, path := storeApp(t)
	csv := filepath.Join(filepath.Dir(filepath.Dir(path)), "Room_Status.csv")
	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644)
	h, err := utility.FileHash(csv)
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	initPostMaps(a)
	a.utilityChecked["room-status"] = csv + "|" + h
	a.utilityFiles["room-status"] = csv
	a.updateReady["remove-stamp"] = ""
	a.lastPost[a.abs("in")] = "somewhere" // the hotel has posted; there is no store
	a.mu.Unlock()

	if s := a.StoreProblem(); s.Store != storeMissing {
		t.Fatalf("StoreProblem: %+v", s)
	}
	if a.UtilityPostReady("room-status", csv) {
		t.Error("utility post open with a missing store")
	}
	for _, c := range a.UtilityOverview() {
		if c.Kind == "room-status" && c.PostOpen {
			t.Error("overview card open with a missing store")
		}
	}
	calls := len(f.calls)
	if _, err := a.UtilityPostConfirmed("room-status", csv, nil, "HRSSG"); err == nil || !strings.Contains(err.Error(), "posted before") {
		t.Errorf("utility post: %v", err)
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG", 0); err == nil || !strings.Contains(err.Error(), "posted before") {
		t.Errorf("update post: %v", err)
	}
	if len(f.calls) != calls {
		t.Errorf("a refused post ran a command: %v", f.calls[calls:])
	}

	makeStore(t, path) // the store is back: the same checks open the posts
	if !a.UtilityPostReady("room-status", csv) {
		t.Fatal("utility post closed with the store back")
	}
	if _, err := a.UtilityPostConfirmed("room-status", csv, nil, "HRSSG"); err != nil {
		t.Errorf("utility post: %v", err)
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG", 0); err != nil {
		t.Errorf("update post: %v", err)
	}
}

// TestUtilityUpdateSyncFolderAccepted: a sync folder closes the utility and update posts until
// accepted; once accepted, both get --accept-sync-folder.
func TestUtilityUpdateSyncFolderAccepted(t *testing.T) {
	a, f, root := storeApp(t)
	a.paths.Store = filepath.Join(root, "OneDrive - Test", "runs", "store.db")
	os.MkdirAll(store.RunsDir(a.paths.Store), 0o755)
	csv := filepath.Join(root, "Room_Status.csv")
	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644)
	h, _ := utility.FileHash(csv)
	a.mu.Lock()
	initPostMaps(a)
	a.utilityChecked["room-status"] = csv + "|" + h
	a.updateReady["remove-stamp"] = ""
	a.mu.Unlock()
	if a.UtilityPostReady("room-status", csv) {
		t.Fatal("utility post open in a sync folder")
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG", 0); err == nil || !strings.Contains(err.Error(), "OneDrive") {
		t.Fatalf("update post in a sync folder: %v", err)
	}
	if err := a.AcceptSyncFolder(); err != nil {
		t.Fatal(err)
	}
	has := func(args []string) bool {
		for _, x := range args {
			if x == "--accept-sync-folder" {
				return true
			}
		}
		return false
	}
	if _, err := a.UtilityPostConfirmed("room-status", csv, nil, "HRSSG"); err != nil || !has(f.calls[len(f.calls)-1]) {
		t.Errorf("utility post: %v; %v", err, f.calls[len(f.calls)-1])
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG", 0); err != nil || !has(f.calls[len(f.calls)-1]) {
		t.Errorf("update post: %v; %v", err, f.calls[len(f.calls)-1])
	}
}

// initPostMaps makes the maps a test fills by hand (the app makes them as it goes).
func initPostMaps(a *App) {
	if a.utilityChecked == nil {
		a.utilityChecked = map[string]string{}
	}
	if a.utilityFiles == nil {
		a.utilityFiles = map[string]string{}
	}
	if a.updateReady == nil {
		a.updateReady = map[string]string{}
	}
}
