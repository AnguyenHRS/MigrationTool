package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// callTiming sets the batch writer's limits for one test and counts its commits.
func callTiming(t testing.TB, batch int, flush time.Duration) *atomic.Int64 {
	t.Helper()
	oldBatch, oldFlush, oldHook := callBatch, callFlush, beforeCallCommit
	t.Cleanup(func() { callBatch, callFlush, beforeCallCommit = oldBatch, oldFlush, oldHook })
	var commits atomic.Int64
	callBatch, callFlush = batch, flush
	beforeCallCommit = func() error { commits.Add(1); return nil }
	return &commits
}

func openCallStore(t testing.TB) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "store.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, path
}

// otherConn reads the store as another process would: committed rows only.
func otherConn(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func countRows(t testing.TB, db *sql.DB, where string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM HttpRequest WHERE ` + where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func read(run string, i int) Call {
	return Call{RunID: run, Job: JobRef{Entity: EntityProfile, SrcID: fmt.Sprint(i), Step: StepCreate},
		Time: time.Now(), Method: "GET", Path: "/crm/v1/profiles", Status: 200, Duration: time.Millisecond}
}

// TestRecordCallBatched (phase 55c): reads from many workers are all stored, a few commits for
// hundreds of rows; the writes between them keep their own rows and answers.
func TestRecordCallBatched(t *testing.T) {
	ctx := context.Background()
	commits := callTiming(t, 256, time.Minute) // only a full batch or Close commits
	st, path := openCallStore(t)
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			for i := range 75 {
				if err := st.RecordCall(ctx, read("r1", w*100+i)); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for i := range 3 {
		id, err := st.StartCall(ctx, Call{RunID: "r1", Time: time.Now(), Method: "POST", Path: "/crm/v1/profiles"})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.FinishCall(ctx, id, Call{Status: 201 + i}); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	st.Close()
	db := otherConn(t, path)
	if n := countRows(t, db, `RequestMethod = 'GET' AND RunId = 'r1' AND HttpResponseCode = 200`); n != 600 {
		t.Errorf("%d read rows, want 600", n)
	}
	if n := countRows(t, db, `RequestMethod = 'POST' AND HttpResponseCode IN (201, 202, 203)`); n != 3 {
		t.Errorf("%d answered write rows, want 3", n)
	}
	if n := commits.Load(); n < 1 || n > 4 {
		t.Errorf("%d commits for 600 reads, want at most 4", n)
	}
}

// TestRecordCallFlushTimer: a lone read is committed within callFlush, without Close.
func TestRecordCallFlushTimer(t *testing.T) {
	callTiming(t, 256, 20*time.Millisecond)
	st, path := openCallStore(t)
	if err := st.RecordCall(context.Background(), read("r1", 1)); err != nil {
		t.Fatal(err)
	}
	db := otherConn(t, path)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if countRows(t, db, `RunId = 'r1'`) == 1 {
			return
		}
	}
	t.Error("the read row was not committed after callFlush")
}

// TestRecordCallReadersFlush: CallCount counts the reads still queued.
func TestRecordCallReadersFlush(t *testing.T) {
	ctx := context.Background()
	callTiming(t, 256, time.Minute)
	st, _ := openCallStore(t)
	for i := range 5 {
		st.RecordCall(ctx, read("r1", i))
	}
	if n, err := st.CallCount(ctx, "r1"); err != nil || n[200] != 5 {
		t.Errorf("CallCount %v %v, want 5 answered 200", n, err)
	}
}

// TestStartCallStillSynchronous: a write's -1 row is committed before StartCall returns, while
// the reads before it still wait in the queue (phase 32c unchanged).
func TestStartCallStillSynchronous(t *testing.T) {
	ctx := context.Background()
	callTiming(t, 256, time.Minute)
	st, path := openCallStore(t)
	for i := range 10 {
		st.RecordCall(ctx, read("r1", i))
	}
	if _, err := st.StartCall(ctx, Call{RunID: "r1", Time: time.Now(), Method: "PUT", Path: "/rsv/v1/hotels/H/reservations/1"}); err != nil {
		t.Fatal(err)
	}
	db := otherConn(t, path)
	if n := countRows(t, db, `RequestMethod = 'PUT' AND HttpResponseCode = -1`); n != 1 {
		t.Errorf("%d write rows before the send, want 1", n)
	}
	if n := countRows(t, db, `RequestMethod = 'GET'`); n != 0 {
		t.Errorf("%d read rows committed, want 0 (still queued)", n)
	}
	st.Close()
	if n := countRows(t, db, `RequestMethod = 'GET'`); n != 10 {
		t.Errorf("%d read rows after Close, want 10", n)
	}
}

// TestRecordCallCommitFails: a batch the disk refuses reaches OnWriteError (a post stops) and
// the next RecordCall returns it; writes are still logged before they are sent.
func TestRecordCallCommitFails(t *testing.T) {
	ctx := context.Background()
	callTiming(t, 256, time.Minute)
	disk := errors.New("disk full")
	beforeCallCommit = func() error { return disk }
	st, path := openCallStore(t)
	var reported atomic.Value
	st.OnWriteError(func(err error) { reported.CompareAndSwap(nil, err) })
	if err := st.RecordCall(ctx, read("r1", 1)); err != nil {
		t.Fatalf("first RecordCall: %v (the batch is not committed yet)", err)
	}
	st.FlushCalls()
	if err, _ := reported.Load().(error); !errors.Is(err, disk) {
		t.Errorf("OnWriteError got %v, want the disk error", err)
	}
	if err := st.RecordCall(ctx, read("r1", 2)); !errors.Is(err, disk) {
		t.Errorf("next RecordCall: %v, want the disk error", err)
	}
	if _, err := st.StartCall(ctx, Call{RunID: "r1", Time: time.Now(), Method: "POST", Path: "/crm/v1/profiles"}); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, otherConn(t, path), `RequestMethod = 'POST'`); n != 1 {
		t.Errorf("%d write rows, want 1", n)
	}
}

// TestRecordCallAfterClose: an error, never a panic on the closed queue.
func TestRecordCallAfterClose(t *testing.T) {
	ctx := context.Background()
	st, _ := openCallStore(t)
	st.RecordCall(ctx, read("r1", 1))
	st.Close()
	if err := st.RecordCall(ctx, read("r1", 2)); err == nil {
		t.Error("RecordCall after Close: no error")
	}
	st.FlushCalls() // no-op
	// A store that never logged a read closes without a writer.
	st2, _ := openCallStore(t)
	if err := st2.Close(); err != nil {
		t.Error(err)
	}
	if err := st2.RecordCall(ctx, read("r1", 3)); err == nil {
		t.Error("RecordCall after Close of an unused store: no error")
	}
}

// BenchmarkRecordCall compares a read row committed on its own (before phase 55c) with the
// batched writer, 4 workers logging at once; the batched case includes its final commit.
func BenchmarkRecordCall(b *testing.B) {
	ctx := context.Background()
	b.Run("one commit each", func(b *testing.B) {
		st, _ := openCallStore(b)
		b.SetParallelism(4)
		b.RunParallel(func(pb *testing.PB) {
			for i := 0; pb.Next(); i++ {
				if _, err := st.insertCall(ctx, read("r1", i)); err != nil {
					b.Error(err)
				}
			}
		})
	})
	b.Run("batched", func(b *testing.B) {
		st, _ := openCallStore(b)
		b.SetParallelism(4)
		b.RunParallel(func(pb *testing.PB) {
			for i := 0; pb.Next(); i++ {
				if err := st.RecordCall(ctx, read("r1", i)); err != nil {
					b.Error(err)
				}
			}
		})
		st.FlushCalls()
	})
}
