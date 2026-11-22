package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func rawFiles(t *testing.T, s *Store) string {
	t.Helper()
	rows, err := s.db.Query(`SELECT Filename, ContentHash, Operation, FileProcessingStatus FROM RawFile ORDER BY Filename, ContentHash`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var f, h, op, st string
		if err := rows.Scan(&f, &h, &op, &st); err != nil {
			t.Fatal(err)
		}
		got = append(got, f+":"+h+":"+op+":"+st)
	}
	return strings.Join(got, ",")
}

// TestRecordFilesOneTransaction: one RecordFiles call gives the rows of one RecordFile call per
// file (Create, Update for new content, the same content only touched), and a failure partway
// leaves nothing of the call.
func TestRecordFilesOneTransaction(t *testing.T) {
	ctx := context.Background()
	list := []FileInfo{
		{Filename: "a.xml", Hash: "h1", Type: "Profile"},
		{Filename: "a.xml", Hash: "h1", Type: "Profile"},
		{Filename: "a.xml", Hash: "h2", Type: "Profile"},
		{Filename: "b.xml", Hash: "h3", Type: "Reservation"},
	}
	one, _ := Open(filepath.Join(t.TempDir(), "one.db"))
	defer one.Close()
	for _, f := range list {
		if err := one.RecordFile(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	batch, _ := Open(filepath.Join(t.TempDir(), "batch.db"))
	defer batch.Close()
	if err := batch.RecordFiles(ctx, list); err != nil {
		t.Fatal(err)
	}
	want := "a.xml:h1:Create:Pending,a.xml:h2:Update:Pending,b.xml:h3:Create:Pending"
	if got := rawFiles(t, one); got != want {
		t.Errorf("one by one %s", got)
	}
	if got := rawFiles(t, batch); got != want {
		t.Errorf("one call %s", got)
	}

	// A write refused at the third file: the first two are not kept either.
	s, _ := Open(filepath.Join(t.TempDir(), "fail.db"))
	defer s.Close()
	if _, err := s.db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON RawFile WHEN NEW.Filename = 'bad.xml'
		BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	err := s.RecordFiles(ctx, []FileInfo{{Filename: "x.xml", Hash: "1"}, {Filename: "y.xml", Hash: "2"}, {Filename: "bad.xml", Hash: "3"}})
	if err == nil {
		t.Fatal("no error")
	}
	if got := rawFiles(t, s); got != "" {
		t.Errorf("partial rows kept: %s", got)
	}
}

// TestUpdateRunFileStatusesScoped: a post updates the status of its own files and of the files
// of jobs its run moved; another file keeps its status, which the full update would change.
func TestUpdateRunFileStatusesScoped(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(filepath.Join(t.TempDir(), "store.db"))
	defer s.Close()
	s.RecordFiles(ctx, []FileInfo{
		{Filename: "run.xml", Hash: "r"},
		{Filename: "verified.xml", Hash: "v"},
		{Filename: "other.xml", Hash: "o"},
	})
	done := func(src, file, hash string) {
		j, _ := s.Enqueue(ctx, EntityProfile, src, StepCreate, file, hash)
		j, _ = s.Begin(ctx, j)
		if _, err := s.Done(ctx, j, "7"+src); err != nil {
			t.Fatal(err)
		}
	}
	done("3", "other.xml", "o") // outside any run, its status not updated yet

	s.SetResultJournal("", "run1")
	done("1", "run.xml", "r")
	done("2", "verified.xml", "v") // moved by the run, its file not in the list
	if err := s.UpdateRunFileStatuses(ctx, []string{"run.xml"}); err != nil {
		t.Fatal(err)
	}
	want := "other.xml:o:Create:Pending,run.xml:r:Create:Done,verified.xml:v:Create:Done"
	if got := rawFiles(t, s); got != want {
		t.Errorf("scoped %s", got)
	}

	// Outside a run only the list counts (run_id '' would name every job of an older store).
	s.SetResultJournal("", "")
	if err := s.UpdateRunFileStatuses(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := rawFiles(t, s); got != want {
		t.Errorf("outside a run %s", got)
	}

	// The full update gives the same statuses for the run's files.
	if err := s.UpdateFileStatuses(ctx); err != nil {
		t.Fatal(err)
	}
	if got := rawFiles(t, s); got != "other.xml:o:Create:Done,run.xml:r:Create:Done,verified.xml:v:Create:Done" {
		t.Errorf("full %s", got)
	}
}
