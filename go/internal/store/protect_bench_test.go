package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// BenchmarkLivePostGuard measures what phase 32e adds to each live post on a large store
// (about 200 MB: 100k jobs with a 2 KB error text each, a real hotel's size with its call log):
// the quick_check after Open, the VACUUM INTO backup and the checkpoint after the run.
//
//	go test ./internal/store -run x -bench LivePostGuard -benchtime 3x
func BenchmarkLivePostGuard(b *testing.B) {
	path := filepath.Join(b.TempDir(), "runs", "store.db")
	s, err := Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	text := strings.Repeat("x", 2048)
	for i := 0; i < 100000; i++ {
		if _, err := tx.Exec(`INSERT INTO jobs (entity, src_id, step, status, last_error, updated_at, created_at)
			VALUES ('profile', ?, 'create', 'failed', ?, '', '')`, fmt.Sprint(i), text); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	s.Checkpoint()
	b.Run("quick_check", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := s.QuickCheck(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("backup", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := s.Backup(fmt.Sprintf("store-bench-%d", i)); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("checkpoint", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := s.db.Exec(`UPDATE jobs SET attempt = attempt + 1 WHERE src_id = '1'`); err != nil {
				b.Fatal(err)
			}
			if err := s.Checkpoint(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
