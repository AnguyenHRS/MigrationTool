package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Phase 55c: read calls are logged in batches. A write keeps its HttpRequest row committed
// before it is sent (StartCall, phase 32c); a read changes nothing in OPERA Cloud, so its row
// goes through one writer goroutine that commits up to callBatch rows at once, at the latest
// callFlush after the first one waits. With synchronous=FULL each commit is an fsync and the
// store has one connection: one commit per GET held the workers on the disk. A crash may lose
// the read rows of the last callFlush, never a write row.

// The writer's limits (vars for tests).
var (
	callBatch     = 256
	callFlush     = time.Second
	callQueueSize = 4096 // rows waiting before RecordCall blocks: slower, never a lost row
	// beforeCallCommit, when set, runs before each batch; an error fails it as a disk error would.
	beforeCallCommit func() error
)

// callQueue is the Store's batched read log, started by the first RecordCall.
type callQueue struct {
	mu      sync.Mutex // guards started, closed and the sends; Close holds it to close in
	started bool
	closed  bool
	in      chan []any         // insertCallSQL arguments
	flush   chan chan struct{} // FlushCalls: commit what is queued, then close the channel
	done    chan struct{}

	errMu sync.Mutex
	err   error // the first batch that could not be stored
}

// RecordCall adds an answered read to HttpRequest. The row is masked here and committed by the
// writer within callFlush; FlushCalls, CallCount and Close wait for it.
func (s *Store) RecordCall(ctx context.Context, c Call) error {
	if err := s.writable(); err != nil {
		return err
	}
	_, row, err := s.callRow(c)
	if err != nil {
		return err
	}
	q := &s.calls
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return errors.New("job store is closed")
	}
	if !q.started {
		q.started = true
		q.in = make(chan []any, callQueueSize)
		q.flush = make(chan chan struct{})
		q.done = make(chan struct{})
		go s.callLoop()
	}
	q.in <- row
	q.mu.Unlock()
	return q.failure()
}

// FlushCalls returns once every read queued before it is committed (or failed).
func (s *Store) FlushCalls() {
	q := &s.calls
	q.mu.Lock()
	if !q.started || q.closed {
		q.mu.Unlock()
		return
	}
	ack := make(chan struct{})
	q.flush <- ack
	q.mu.Unlock()
	<-ack
}

// stopCalls commits what is queued and stops the writer (Close). RecordCall fails afterwards.
func (s *Store) stopCalls() {
	q := &s.calls
	q.mu.Lock()
	started := q.started && !q.closed
	q.closed = true
	if started {
		close(q.in)
	}
	q.mu.Unlock()
	if started {
		<-q.done
	}
}

func (q *callQueue) failure() error {
	q.errMu.Lock()
	defer q.errMu.Unlock()
	if q.err != nil {
		return fmt.Errorf("read calls could not be logged: %w", q.err)
	}
	return nil
}

func (q *callQueue) fail(err error) {
	if err == nil {
		return
	}
	q.errMu.Lock()
	if q.err == nil {
		q.err = err
	}
	q.errMu.Unlock()
}

func (s *Store) callLoop() {
	q := &s.calls
	defer close(q.done)
	batch := make([][]any, 0, callBatch)
	timer := time.NewTimer(callFlush)
	timer.Stop()
	commit := func() {
		timer.Stop()
		if len(batch) > 0 {
			q.fail(s.commitCalls(batch))
			batch = batch[:0]
		}
	}
	add := func(row []any) {
		batch = append(batch, row)
		if len(batch) >= callBatch {
			commit()
		} else if len(batch) == 1 {
			timer.Reset(callFlush)
		}
	}
	for {
		select {
		case row, ok := <-q.in:
			if !ok {
				commit()
				return
			}
			add(row)
		case ack := <-q.flush:
			// The rows sent before the flush request are already in the channel's buffer.
			for open := true; open; {
				select {
				case row, ok := <-q.in:
					if !ok {
						open = false
						break
					}
					add(row)
				default:
					open = false
				}
			}
			commit()
			close(ack)
		case <-timer.C:
			commit()
		}
	}
}

// commitCalls stores a batch in one transaction. Never the run's context: the rows of a stopped
// run are kept. A failure reaches OnWriteError, which stops a post as a lost read row did before.
func (s *Store) commitCalls(rows [][]any) error {
	ctx := context.Background()
	if beforeCallCommit != nil {
		if err := beforeCallCommit(); err != nil {
			s.writeFailed(err)
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.writeFailed(err)
		return err
	}
	defer tx.Rollback()
	for _, r := range rows {
		if _, err := s.exec(ctx, tx, insertCallSQL, r...); err != nil {
			return err // reported by exec
		}
	}
	if err := tx.Commit(); err != nil {
		s.writeFailed(err)
		return err
	}
	return nil
}
