package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/store"
)

// Phase 32n (review H6): live utility and update posts open the job store as post does.

// hskFront puts OPERA Cloud's housekeeping calls (room 0101, Clean) before the live fake, so
// a room-status utility post can run on a protectEnv; puts counts the status changes sent.
type hskFront struct {
	mu     sync.Mutex
	puts   int
	status string // room 0101's status
}

func (f *hskFront) wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/housekeepingOverview", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		fmt.Fprintf(w, `{"housekeepingRoomInfo":{"hasMore":false,"housekeepingRooms":{"room":[{"roomId":"0101","housekeeping":{"housekeepingRoomStatus":{"housekeepingRoomStatus":%q}}}]}}}`, f.status)
	})
	mux.HandleFunc("PUT /hsk/v1/hotels/AJM/rooms/status", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			HousekeepingRoomStatus string `json:"housekeepingRoomStatus"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.puts++
		f.status = body.HousekeepingRoomStatus
		f.mu.Unlock()
		fmt.Fprint(w, `{}`)
	})
	mux.Handle("/", next)
	return mux
}

func (f *hskFront) sent() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.puts
}

// newUtilityEnv is a protectEnv whose fake also answers the room-status utility, with a CSV
// that sets room 0101 to Dirty.
func newUtilityEnv(t *testing.T, dir string) (*protectEnv, *hskFront, string) {
	f := &hskFront{status: "Clean"}
	p := newProtectEnvFront(t, dir, f.wrap)
	csv := filepath.Join(filepath.Dir(p.in), "Room_Status.csv")
	if err := os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p, f, csv
}

// utility runs `utility <args>` with the env's flags and returns the exit code, stdout, stderr.
func (p *protectEnv) utility(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append(append(append([]string{}, p.base...), "utility"), args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// update runs `update <args>` with the env's flags.
func (p *protectEnv) update(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append(append(append([]string{}, p.base...), "update"), args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// damage overwrites pages of the store as TestQuickCheckRefusesPost does.
func (p *protectEnv) damage() {
	raw, _ := os.ReadFile(p.store)
	for i := 4096; i < len(raw) && i < 4096*3; i++ {
		raw[i] = 0xFF
	}
	os.Remove(p.store + "-wal")
	os.Remove(p.store + "-shm")
	os.WriteFile(p.store, raw, 0o644)
}

// TestUtilityPostQuickCheckRefuses: a damaged store stops a live utility post before any write
// and names the newest backup; --restore-store on the utility post puts it back and posts.
func TestUtilityPostQuickCheckRefuses(t *testing.T) {
	p, f, csv := newUtilityEnv(t, "hotel")
	p.post()
	p.post() // the second one leaves a backup
	backup := store.LatestBackup(p.store)
	if backup == "" {
		t.Fatal("no backup")
	}
	p.damage()
	code, _, stderr := p.utility("post", "room-status", csv)
	if code != exitError || !strings.Contains(stderr, "integrity check") || !strings.Contains(stderr, backup) || f.sent() != 0 {
		t.Fatalf("damaged store: exit %d, %d puts; %s", code, f.sent(), stderr)
	}
	if code, _, stderr = p.utility("post", "--restore-store", "room-status", csv); code != exitOK || f.sent() != 1 {
		t.Fatalf("restore: exit %d, %d puts; %s", code, f.sent(), stderr)
	}
	// The store flags belong to a live post.
	for _, args := range [][]string{{"check", "--restore-store", "room-status", csv}, {"post", "--dry-run", "--accept-sync-folder", "room-status", csv}} {
		if code, _, stderr := p.utility(args...); code != exitError || !strings.Contains(stderr, "usage") {
			t.Errorf("%v: exit %d; %s", args, code, stderr)
		}
	}
}

// TestUtilityPostBackup: a live utility post copies a used store before its run
// (backups/store-<run>); a post that stops on its CSV and a dry run make no copy; a first
// utility post on an empty store has nothing to copy.
func TestUtilityPostBackup(t *testing.T) {
	p, f, csv := newUtilityEnv(t, "hotel")
	if code, _, stderr := p.utility("post", "room-status", csv); code != exitOK || f.sent() != 1 {
		t.Fatalf("first utility post: exit %d; %s", code, stderr)
	}
	if got := store.Backups(p.store); len(got) != 0 {
		t.Errorf("a backup of a store with no job: %v", got)
	}
	p.post() // now the store holds jobs
	before := len(store.Backups(p.store))

	bad := filepath.Join(filepath.Dir(csv), "bad.csv")
	os.WriteFile(bad, []byte("RESORT,ROOM\nH,0101\n"), 0o644)
	if code, _, _ := p.utility("post", "room-status", bad); code != exitError {
		t.Errorf("a CSV without ROOM_STATUS: exit %d", code)
	}
	if code, _, stderr := p.utility("post", "--dry-run", "room-status", csv); code != exitOK {
		t.Errorf("dry run: exit %d; %s", code, stderr)
	}
	if got := store.Backups(p.store); len(got) != before {
		t.Fatalf("backups after a failed post and a dry run: %v", got)
	}

	code, out, stderr := p.utility("post", "room-status", csv)
	if code != exitOK {
		t.Fatalf("utility post: exit %d; %s", code, stderr)
	}
	var res utilityRun
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	got := store.Backups(p.store)
	if len(got) != before+1 {
		t.Fatalf("backups: %v", got)
	}
	latest := store.LatestBackup(p.store)
	if !strings.HasPrefix(filepath.Base(latest), "store-"+res.Run) {
		t.Errorf("backup %s, run %s", latest, res.Run)
	}
	ro, err := store.OpenReadOnly(latest)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if has, _ := ro.HasJobs(context.Background()); !has {
		t.Error("the backup holds no job")
	}
}

// TestUtilityPostSyncFolderRefused: a store in a sync client's folder refuses a live utility
// post until --accept-sync-folder is given.
func TestUtilityPostSyncFolderRefused(t *testing.T) {
	p, f, csv := newUtilityEnv(t, "OneDrive - Test")
	code, _, stderr := p.utility("post", "room-status", csv)
	if code != exitError || !strings.Contains(stderr, "--accept-sync-folder") || f.sent() != 0 {
		t.Fatalf("sync folder: exit %d, %d puts; %s", code, f.sent(), stderr)
	}
	if _, err := os.Stat(p.store); err == nil {
		t.Error("the refused post created a store")
	}
	if code, _, stderr = p.utility("post", "--accept-sync-folder", "room-status", csv); code != exitOK || f.sent() != 1 || !strings.Contains(stderr, "warning: the job store is in a OneDrive") {
		t.Fatalf("accepted: exit %d, %d puts; %s", code, f.sent(), stderr)
	}
}

// TestUtilityPostRecovers: a post killed earlier (its run row never finished) is summed up by
// the next utility post, as the next post would.
func TestUtilityPostRecovers(t *testing.T) {
	p, _, csv := newUtilityEnv(t, "hotel")
	p.post()
	st, err := store.Open(p.store)
	if err != nil {
		t.Fatal(err)
	}
	const killed = "20260101-000000"
	if err := st.StartRun(context.Background(), killed, "post"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	code, _, stderr := p.utility("post", "room-status", csv)
	if code != exitOK || !strings.Contains(stderr, "the post "+killed+" was interrupted") {
		t.Fatalf("exit %d; %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(p.store), killed, "summary.json")); err != nil {
		t.Errorf("the interrupted run got no summary: %v", err)
	}
}

// TestUpdatePostMissingStoreRefused: a hotel that has posted and lost its store gets no live
// update post, whether the action reads a file (profile-note) or the store (remove-stamp);
// nothing is sent and no store is created.
func TestUpdatePostMissingStoreRefused(t *testing.T) {
	p := newProtectEnv(t, "hotel")
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("first post: exit %d; %s", code, stderr)
	}
	// remove-stamp needs the stamp's keyword type, or it stops on the setting.
	os.WriteFile(p.base[3], []byte(`{"hotelTimeZone": "Asia/Bangkok", "workers": 2, "v5IdKeywordType": "V5ID"}`), 0o644)
	writes := p.writes()
	p.removeStore()
	// The runs folder goes too: the hotel's record alone knows the post (phase 32m).
	os.RemoveAll(filepath.Dir(p.store))

	csv := filepath.Join(t.TempDir(), "notes.csv")
	os.WriteFile(csv, []byte("NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n49463,GEN,,a note\n"), 0o644)
	for _, args := range [][]string{{"post", "profile-note", csv}, {"post", "remove-stamp"}} {
		code, _, stderr := p.update(args...)
		if code != exitError || !strings.Contains(stderr, "job store is missing") || p.writes() != writes {
			t.Errorf("%v: exit %d, %d new writes; %s", args, code, p.writes()-writes, stderr)
		}
		if _, err := os.Stat(p.store); err == nil {
			t.Errorf("%v created a store", args)
		}
	}
}
