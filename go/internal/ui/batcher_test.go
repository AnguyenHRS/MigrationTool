package ui

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/orchestrator"
)

// TestEventBatcher (phase 32a): events and log lines are sent as running totals and the last
// lines, one batch per tick and only when something changed; close sends what is left.
func TestEventBatcher(t *testing.T) {
	var got []PostBatch
	b := newEventBatcher(func(p PostBatch) { got = append(got, p) })
	b.flush()
	if len(got) != 0 {
		t.Fatalf("a batch with nothing in it: %+v", got)
	}
	for i := 0; i < 1000; i++ {
		b.event(orchestrator.Event{Kind: "profile", Outcome: "created"})
	}
	b.event(orchestrator.Event{Kind: "reservation", Outcome: "failed"})
	for i := 1; i <= 20; i++ {
		b.line(fmt.Sprintf("line %d", i))
	}
	b.flush()
	b.flush() // nothing changed: no second batch
	if len(got) != 1 {
		t.Fatalf("%d batches, want 1", len(got))
	}
	want := map[string]map[string]int{"profile": {"created": 1000}, "reservation": {"failed": 1}}
	if !reflect.DeepEqual(got[0].Counts, want) {
		t.Errorf("counts %v", got[0].Counts)
	}
	if len(got[0].Lines) != batchLines || got[0].Lines[0] != "line 9" || got[0].Lines[batchLines-1] != "line 20" {
		t.Errorf("lines %v", got[0].Lines)
	}
	// Running totals: the next batch holds everything so far, and the one sent is a copy.
	b.event(orchestrator.Event{Kind: "profile", Outcome: "created"})
	b.close()
	if len(got) != 2 || got[1].Counts["profile"]["created"] != 1001 || got[0].Counts["profile"]["created"] != 1000 {
		t.Errorf("batches %+v", got)
	}
}

// TestEventBatcherTicks: with the ticker on, thousands of events from several workers make a
// few batches, and the last one, sent by close, has every event.
func TestEventBatcherTicks(t *testing.T) {
	var mu sync.Mutex
	var got []PostBatch
	b := newEventBatcher(func(p PostBatch) {
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
	})
	b.start(10 * time.Millisecond)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 1500; i++ {
				b.event(orchestrator.Event{Kind: "profile", Outcome: "created"})
				if i%300 == 0 {
					time.Sleep(15 * time.Millisecond)
				}
			}
		}()
	}
	wg.Wait()
	b.close()
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 || len(got) > 100 || got[len(got)-1].Counts["profile"]["created"] != 6000 {
		t.Errorf("%d batches, last %+v", len(got), got[len(got)-1])
	}
}

// TestBatcherCarriesPauseReason (phase 32f): an outage pause reaches the page in the next batch,
// and Resume clears it there.
func TestBatcherCarriesPauseReason(t *testing.T) {
	var got []PostBatch
	b := newEventBatcher(func(p PostBatch) { got = append(got, p) })
	ctrl := orchestrator.NewControl()
	ctrl.OnPause = b.paused
	ctrl.PauseFor("OPERA Cloud did not answer 5 calls in a row")
	b.flush()
	ctrl.Resume()
	b.flush()
	if len(got) != 2 || got[0].PausedReason != "OPERA Cloud did not answer 5 calls in a row" || got[1].PausedReason != "" {
		t.Fatalf("batches %+v", got)
	}
}

// TestBatcherCountsFiles (phase 39c): the batch counts files, once each, with the older versions
// sorted with a record, and carries the total the post takes.
func TestBatcherCountsFiles(t *testing.T) {
	var got []PostBatch
	b := newEventBatcher(func(p PostBatch) { got = append(got, p) })
	b.filesTotal(25)
	b.event(orchestrator.Event{Kind: "reservation", Outcome: "created", File: "a.xml"})
	b.event(orchestrator.Event{Kind: "reservation", Outcome: "created", File: "a.xml"}) // a sharer in the same file
	b.event(orchestrator.Event{Kind: "reservation", Outcome: "failed", File: "b.xml", Also: []string{"b-old.xml"}})
	b.flush()
	if len(got) != 1 || got[0].Files != 3 || got[0].FilesTotal != 25 {
		t.Errorf("batches %+v", got)
	}
}
