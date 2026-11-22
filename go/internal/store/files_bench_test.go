package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Phase 32g: the store work a post does besides its OHIP calls.
//
//	go test ./internal/store -run x -bench 'RecordFiles5000|PostStoreWrites' -benchtime 3x

func benchFiles(prefix string, n int) []FileInfo {
	files := make([]FileInfo, n)
	for i := range files {
		files[i] = FileInfo{Filename: fmt.Sprintf("%s%05d.xml", prefix, i), Hash: fmt.Sprintf("h%d", i),
			Type: "Profile", Version: "profile.fidelio.5.0", Size: 4096, LastWriteTime: time.Now()}
	}
	return files
}

// BenchmarkRecordFiles5000 records a 5,000-file folder in a new store (new) and again in a
// store that has seen it (seen: every row only touched).
func BenchmarkRecordFiles5000(b *testing.B) {
	ctx := context.Background()
	files := benchFiles("p", 5000)
	b.Run("new", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			s, err := Open(filepath.Join(b.TempDir(), "store.db"))
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if err := s.RecordFiles(ctx, files); err != nil {
				b.Fatal(err)
			}
			b.StopTimer()
			s.Close()
			b.StartTimer()
		}
	})
	b.Run("seen", func(b *testing.B) {
		s, err := Open(filepath.Join(b.TempDir(), "store.db"))
		if err != nil {
			b.Fatal(err)
		}
		defer s.Close()
		if err := s.RecordFiles(ctx, files); err != nil {
			b.Fatal(err)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := s.RecordFiles(ctx, files); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkPostStoreWrites is one post of 50 profiles in a store that already holds a hotel's
// history (20,000 files, each with its done create job): the files recorded, per record
// enqueue, begin, the call row before the send and its answer, done, then the file statuses.
func BenchmarkPostStoreWrites(b *testing.B) {
	ctx := context.Background()
	s, err := Open(filepath.Join(b.TempDir(), "store.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	t := now()
	for i := 0; i < 20000; i++ {
		f, h := fmt.Sprintf("old%05d.xml", i), fmt.Sprintf("o%d", i)
		if _, err := tx.Exec(`INSERT INTO RawFile (Id, Filename, ContentHash, FileType, CreateDateTime, UpdateDateTime)
			VALUES (?, ?, ?, 'Profile', ?, ?)`, f, f, h, t, t); err != nil {
			b.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO jobs (entity, src_id, step, status, dst_id, file, file_hash, updated_at, created_at, run_id)
			VALUES ('profile', ?, 'create', 'done', ?, ?, ?, ?, ?, 'old')`, "o"+fmt.Sprint(i), fmt.Sprint(i), f, h, t, t); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run := fmt.Sprintf("run%d", i)
		s.SetResultJournal("", run)
		files := benchFiles(run+"-", 50)
		if err := s.RecordFiles(ctx, files); err != nil {
			b.Fatal(err)
		}
		names := make([]string, len(files))
		for k, f := range files {
			names[k] = f.Filename
			j, err := s.Enqueue(ctx, EntityProfile, f.Filename, StepCreate, f.Filename, f.Hash)
			if err != nil {
				b.Fatal(err)
			}
			if j, err = s.Begin(ctx, j); err != nil {
				b.Fatal(err)
			}
			c := Call{RunID: run, Job: JobRef{Entity: EntityProfile, SrcID: f.Filename, Step: StepCreate}, Time: time.Now(), Method: "POST", Path: "/crm/v1/profiles"}
			id, err := s.StartCall(ctx, c)
			if err != nil {
				b.Fatal(err)
			}
			c.Status = 201
			if err := s.FinishCall(ctx, id, c); err != nil {
				b.Fatal(err)
			}
			if _, err := s.Done(ctx, j, fmt.Sprint(900000+k)); err != nil {
				b.Fatal(err)
			}
		}
		if err := s.UpdateRunFileStatuses(ctx, names); err != nil {
			b.Fatal(err)
		}
	}
}
