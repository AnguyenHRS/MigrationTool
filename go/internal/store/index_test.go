package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestCloudIDIndex (phase 47): the store gets the jobs_dst index when it opens, without a new
// schema version (an older build still opens it), and CreatesWithCloudID uses it.
func TestCloudIDIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.db")
	for i := 0; i < 2; i++ { // a new store, then an existing one at the current version
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var n, v int
		if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'jobs_dst'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if n != 1 || v != schemaVersion {
			t.Errorf("open %d: index %d, version %d (want %d)", i, n, v, schemaVersion)
		}
		var detail string
		var id, parent, unused int
		if err := s.db.QueryRow(`EXPLAIN QUERY PLAN SELECT src_id FROM jobs WHERE entity = ? AND step = ? AND status = 'done' AND dst_id = ?`,
			EntityProfile, StepCreate, "900").Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(detail, "jobs_dst") {
			t.Errorf("open %d: query plan %q does not use jobs_dst", i, detail)
		}
		if _, err := s.CreatesWithCloudID(context.Background(), EntityProfile, "900"); err != nil {
			t.Error(err)
		}
		s.Close()
	}
}
