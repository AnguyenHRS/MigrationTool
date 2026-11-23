package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// protectEnv is a live post of two profiles against the fake OPERA Cloud (a local test
// server, as in post_live_test.go), with the store under a folder named dir (so a test can put
// it in a "OneDrive" folder).
type protectEnv struct {
	t     *testing.T
	fake  *liveFake
	base  []string
	in    string
	store string
}

func newProtectEnv(t *testing.T, dir string) *protectEnv {
	return newProtectEnvFront(t, dir, nil)
}

// newProtectEnvFront is newProtectEnv with front, when not nil, put before the live fake (the
// utility tests add OPERA Cloud's housekeeping calls).
func newProtectEnvFront(t *testing.T, dir string, front func(http.Handler) http.Handler) *protectEnv {
	// The fake's port can be one an earlier test used: its hotel record must not be met here.
	ownStateDir(t)
	h, fake := liveFakeHandler()
	if front != nil {
		h = front(h)
	}
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n") // the fake is not an oc-test.com host
	root := filepath.Join(t.TempDir(), dir)
	in := filepath.Join(root, "in")
	os.MkdirAll(in, 0o755)
	for _, id := range []string{"49463", "11214"} {
		os.WriteFile(filepath.Join(in, id+".xml"), mustReadFile(t, "../../../testdata/samples/profile/"+id+".xml"), 0o644)
	}
	settings := filepath.Join(root, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "workers": 2}`), 0o644)
	p := &protectEnv{t: t, fake: fake, in: in, store: filepath.Join(root, "runs", "store.db")}
	p.base = []string{"--env", env, "--settings", settings, "--store", p.store,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue"}
	return p
}

// post runs `post <flags> <folder>` and returns the exit code and stderr.
func (p *protectEnv) post(flags ...string) (int, string) {
	var stdout, stderr bytes.Buffer
	args := append(append(append([]string{}, p.base...), "post"), flags...)
	code := run(context.Background(), append(args, p.in), &stdout, &stderr)
	return code, stderr.String()
}

func (p *protectEnv) writes() int {
	p.fake.mu.Lock()
	defer p.fake.mu.Unlock()
	return len(p.fake.posts)
}

func (p *protectEnv) removeStore() {
	for _, f := range []string{p.store, p.store + "-wal", p.store + "-shm"} {
		os.Remove(f)
	}
}

// TestBackupBeforePost (phase 32e): the first post of a new store has nothing to protect; the
// next one copies the store before it sends, and the copy holds what the first one did.
func TestBackupBeforePost(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("first post: exit %d; %s", code, stderr)
	}
	if got := store.Backups(p.store); len(got) != 0 {
		t.Errorf("a backup of an empty store: %v", got)
	}
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("second post: exit %d; %s", code, stderr)
	}
	got := store.Backups(p.store)
	if len(got) != 1 || !strings.HasPrefix(filepath.Base(got[0]), "store-2") {
		t.Fatalf("backups: %v", got)
	}
	ro, err := store.OpenReadOnly(got[0])
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if has, _ := ro.HasJobs(context.Background()); !has {
		t.Errorf("the backup holds no job")
	}
	if err := ro.QuickCheck(context.Background()); err != nil {
		t.Errorf("the backup fails its check: %v", err)
	}
}

// TestQuickCheckRefusesPost: a damaged store stops a live post before it writes anything and
// the text names the newest backup; --restore-store puts the backup back and the post goes on
// without creating anything twice.
func TestQuickCheckRefusesPost(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	p.post()
	p.post() // the second one leaves a backup
	writes := p.writes()
	backup := store.LatestBackup(p.store)
	if backup == "" {
		t.Fatal("no backup")
	}
	raw, _ := os.ReadFile(p.store)
	for i := 4096; i < len(raw) && i < 4096*3; i++ {
		raw[i] = 0xFF
	}
	os.Remove(p.store + "-wal")
	os.Remove(p.store + "-shm")
	os.WriteFile(p.store, raw, 0o644)

	code, stderr := p.post()
	if code != exitError || !strings.Contains(stderr, "integrity check") || !strings.Contains(stderr, backup) || p.writes() != writes {
		t.Fatalf("damaged store: exit %d, %d new writes; %s", code, p.writes()-writes, stderr)
	}
	if code, stderr = p.post("--restore-store"); code != exitOK || p.writes() != writes {
		t.Fatalf("restore: exit %d, %d new writes; %s", code, p.writes()-writes, stderr)
	}
	if aside, _ := filepath.Glob(p.store + ".aside-*"); len(aside) == 0 {
		t.Errorf("the damaged store was not kept aside")
	}
	if code, stderr = p.post("--restore-store"); code != exitError || !strings.Contains(stderr, "nothing to restore") {
		t.Errorf("--restore-store on a good store: exit %d; %s", code, stderr)
	}
}

// TestMissingStoreRefused: a hotel that has posted before does not get an empty store
// silently. The refusal names the backup and the two ways out.
func TestMissingStoreRefused(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	p.post()
	p.post()
	writes := p.writes()
	p.removeStore()
	code, stderr := p.post()
	if code != exitError || !strings.Contains(stderr, "job store is missing") || !strings.Contains(stderr, "--restore-store") ||
		!strings.Contains(stderr, "--new-store") || p.writes() != writes {
		t.Fatalf("missing store: exit %d, %d new writes; %s", code, p.writes()-writes, stderr)
	}
	if _, err := os.Stat(p.store); err == nil {
		t.Fatal("the refused post created a store")
	}
	if code, stderr = p.post("--new-store", "WRONG"); code != exitError || !strings.Contains(stderr, "hotel code AJM") {
		t.Errorf("wrong hotel code: exit %d; %s", code, stderr)
	}
	if code, stderr = p.post("--restore-store"); code != exitOK || p.writes() != writes {
		t.Errorf("restore: exit %d, %d new writes; %s", code, p.writes()-writes, stderr)
	}
	// A new store on purpose, with the hotel code (any case).
	p.removeStore()
	if code, stderr = p.post("--new-store", "ajm"); code != exitOK || !strings.Contains(stderr, "new empty job store") {
		t.Errorf("--new-store: exit %d; %s", code, stderr)
	}
}

// TestMissingStoreNewHotel: no store and no post history is a new hotel; the folder of a dry
// run is not history.
func TestMissingStoreNewHotel(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	var stdout, stderr bytes.Buffer
	args := append(append(append([]string{}, p.base...), "post", "--dry-run"), p.in)
	run(context.Background(), args, &stdout, &stderr)
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("a new hotel after a dry run: exit %d; %s", code, stderr)
	}
}

// TestSyncFolderRefusesPost: a store in a sync client's folder is refused until it is
// accepted, and --accept-sync-folder is not for a dry run.
func TestSyncFolderRefusesPost(t *testing.T) {
	p := newProtectEnv(t, "OneDrive - Test")
	code, stderr := p.post()
	if code != exitError || !strings.Contains(stderr, "--accept-sync-folder") || p.writes() != 0 {
		t.Fatalf("sync folder: exit %d, %d writes; %s", code, p.writes(), stderr)
	}
	if code, stderr = p.post("--accept-sync-folder"); code != exitOK || !strings.Contains(stderr, "warning: the job store is in a OneDrive") {
		t.Fatalf("accepted: exit %d; %s", code, stderr)
	}
	if code, stderr = p.post("--dry-run", "--accept-sync-folder"); code != exitError || !strings.Contains(stderr, "only for a live post") {
		t.Errorf("dry run with the flag: exit %d; %s", code, stderr)
	}
}

// TestEmptyStoreWithHistoryRefused: a blank store (no job, no run) where the hotel has posted
// is what another command or an older build left in place of a lost store; it is refused
// like a missing one, and --new-store accepts it as the new store.
func TestEmptyStoreWithHistoryRefused(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	p.post()
	writes := p.writes()
	p.removeStore()
	if err := store.StartNew(p.store); err != nil { // the blank store an older build would make
		t.Fatal(err)
	}
	code, stderr := p.post()
	if code != exitError || !strings.Contains(stderr, "job store is missing") || p.writes() != writes {
		t.Fatalf("blank store: exit %d, %d new writes; %s", code, p.writes()-writes, stderr)
	}
	if code, stderr = p.post("--new-store", "AJM"); code != exitOK {
		t.Errorf("--new-store on a blank store: exit %d; %s", code, stderr)
	}
}

// TestRestoreOlderBackupNoDuplicates: the backup is taken before a post, so a store restored
// from it lacks what that post created; the next post finds those records in OPERA Cloud
// (search before create) and creates nothing twice.
func TestRestoreOlderBackupNoDuplicates(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	later := filepath.Join(filepath.Dir(p.in), "11214.xml")
	if err := os.Rename(filepath.Join(p.in, "11214.xml"), later); err != nil {
		t.Fatal(err)
	}
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("first post: exit %d; %s", code, stderr)
	}
	os.Rename(later, filepath.Join(p.in, "11214.xml"))
	if code, stderr := p.post(); code != exitOK { // backed up before: holds 49463 only
		t.Fatalf("second post: exit %d; %s", code, stderr)
	}
	writes := p.writes()
	p.removeStore()
	if code, stderr := p.post("--restore-store"); code != exitOK || p.writes() != writes {
		n := p.writes()
		p.fake.mu.Lock()
		extra := append([]string{}, p.fake.posts[writes:]...)
		p.fake.mu.Unlock()
		t.Errorf("after restoring the older backup: exit %d, %d new writes %v; %s", code, n-writes, extra, stderr)
	}
}
