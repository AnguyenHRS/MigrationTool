package audit

import (
	"context"
	"sync"
	"time"
)

// WriterOptions tune the writer.
type WriterOptions struct {
	// Batch is the most rows one commit holds; 1 = a commit per row. Default 256.
	Batch int
	// Flush is the longest a row waits before its commit. Default 500 ms.
	Flush time.Duration
	// Queue is the number of rows waiting before Add blocks (the post slows rather than losing
	// a body). Default 4096.
	Queue int
	// Secrets gives the run's tokens and card numbers, removed from every body (Scrub).
	Secrets func() []string
	// Warn reports the first write error of a run; later ones are counted, not repeated.
	Warn func(string)
	// BeforeCommit, when set, runs before each commit; an error fails that commit as a disk
	// error would (tests of a post whose audit copy cannot be written).
	BeforeCommit func() error
}

// Writer stores entries from many workers through one goroutine, so audit.db has one writer
// and a slow disk never holds a worker for longer than the queue allows.
type Writer struct {
	db   *DB
	opt  WriterOptions
	in   chan prepared
	done chan struct{}

	mu       sync.Mutex
	failed   int  // rows not stored
	warned   bool // the first error was reported
	runs     map[string]bool
	closeErr error
}

type prepared struct {
	entry Entry
	hash  string
	blob  []byte
}

// NewWriter starts the writer.
func NewWriter(db *DB, opt WriterOptions) *Writer {
	if opt.Batch < 1 {
		opt.Batch = 256
	}
	if opt.Flush <= 0 {
		opt.Flush = 500 * time.Millisecond
	}
	if opt.Queue < 1 {
		opt.Queue = 4096
	}
	w := &Writer{db: db, opt: opt, in: make(chan prepared, opt.Queue), done: make(chan struct{}), runs: map[string]bool{}}
	go w.loop()
	return w
}

// Add queues an entry. The body is scrubbed and compressed here, on the caller's goroutine,
// so that work is spread over the workers and the writer only commits.
func (w *Writer) Add(e Entry) {
	w.in <- w.prepare(e)
}

// Failed is the number of entries that could not be stored.
func (w *Writer) Failed() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failed
}

// Close stores what is queued and stops the writer. It does not close the DB.
func (w *Writer) Close() error {
	close(w.in)
	<-w.done
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closeErr
}

func (w *Writer) loop() {
	defer close(w.done)
	batch := make([]prepared, 0, w.opt.Batch)
	timer := time.NewTimer(w.opt.Flush)
	timer.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		w.commit(batch)
		batch = batch[:0]
	}
	for {
		select {
		case p, ok := <-w.in:
			if !ok {
				flush()
				return
			}
			batch = append(batch, p)
			if len(batch) >= w.opt.Batch {
				timer.Stop()
				flush()
			} else if len(batch) == 1 {
				timer.Reset(w.opt.Flush)
			}
		case <-timer.C:
			flush()
		}
	}
}

func (w *Writer) prepare(e Entry) prepared {
	var secrets []string
	if w.opt.Secrets != nil {
		secrets = w.opt.Secrets()
	}
	body := Scrub(e.Body, secrets)
	return prepared{entry: e, hash: BodyHash(body), blob: compress(body)}
}

func (w *Writer) commit(batch []prepared) {
	// The rows of a lost answer or a stop must still be kept: never the post's context.
	ctx := context.Background()
	var err error
	if w.opt.BeforeCommit != nil {
		err = w.opt.BeforeCommit()
	}
	if err == nil {
		err = w.db.insert(ctx, batch)
	}
	if err == nil {
		return
	}
	w.mu.Lock()
	w.failed += len(batch)
	first := !w.warned
	w.warned = true
	if w.closeErr == nil {
		w.closeErr = err
	}
	w.mu.Unlock()
	for _, p := range batch {
		if !w.runs[p.entry.Run] {
			w.runs[p.entry.Run] = true
			w.db.MarkIncomplete(ctx, p.entry.Run)
		}
	}
	if first && w.opt.Warn != nil {
		w.opt.Warn("audit: request bodies could not be kept (" + err.Error() + "); the post goes on, audit.db marks the run incomplete")
	}
}
