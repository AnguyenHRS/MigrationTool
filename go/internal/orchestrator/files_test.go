package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// TestFileOutcomes: every file of a run gets one outcome, the worst of its records: a posted
// reservation (with its embedded profiles) is Success; one whose routing is refused is Pending
// (created, only a later step refused: phase 39b);
// one posted before its block, its link waiting, is Pending; a file that cannot be read is
// Failed; a re-run of a done file is Success.
func TestFileOutcomes(t *testing.T) {
	ctx := context.Background()
	cloud := &routingRefused{fakeCloud: newFakeCloud(), pmsid: "29525401"}
	files := copyReservations(t, "30081651", "29525401")
	bad := filepath.Join(filepath.Dir(files[0]), "broken.xml")
	os.WriteFile(bad, []byte("<not oxi"), 0o644)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(ctx, append(files, bad), postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 3 || res.Files[bad] != FileFailed {
		t.Fatalf("files %v", res.Files)
	}
	// The routing of 29525401 is refused; 30081651's goes through.
	if res.Files[files[1]] != FilePending || res.Files[files[0]] != FileSuccess || !hasProblem(res.Problems, "Overlapping instructions") {
		t.Errorf("files %v; %v", res.Files, errorsOf(res.Problems))
	}
	again, _ := Post(ctx, files[:1], postOptions(t, st, cloud))
	if again.Files[files[0]] != FileSuccess {
		t.Errorf("re-run %v", again.Files)
	}

	// A reservation posted while its block is missing waits for the link: Pending.
	linkCloud := newFakeCloud()
	bst, bfiles := postWithoutBlock(t, linkCloud)
	res, _ = Post(ctx, bfiles[1:], postOptions(t, bst, linkCloud))
	if res.Files[bfiles[1]] != FilePending {
		t.Errorf("waiting block link %v", res.Files)
	}
	if j, _, _ := bst.Get(ctx, store.EntityReservation, "30081651", store.StepBlockLink); j.Status != store.Waiting {
		t.Errorf("link job %+v", j)
	}
}

// routingRefused refuses the routing of one reservation (by its PMSID), the others go through.
type routingRefused struct {
	*fakeCloud
	pmsid string
}

func (c *routingRefused) CreateRouting(ctx context.Context, id string, body []byte) error {
	c.mu.Lock()
	pmsid := c.reservations[id]
	c.mu.Unlock()
	if pmsid == c.pmsid {
		return &ohip.HTTPError{Op: "putRoutingInstructions", Status: 400, Detail: "Overlapping instructions"}
	}
	return c.fakeCloud.CreateRouting(ctx, id, body)
}

// TestFileOutcomeRules (decisions.md 2026-11-24): a refusal or an invalid record goes to Failed,
// a wait or a lost answer to Pending, a record not sent stays in the folder (NotSent); an
// embedded profile's failure only makes its file wait; a step a stop left is NotSent.
func TestFileOutcomeRules(t *testing.T) {
	for _, c := range []struct {
		o    outcome
		want string
	}{
		{outFailed, FileFailed}, {outInvalid, FileFailed}, {outWaiting, FilePending}, {outUnfinished, FilePending},
		{outNotSent, FileNotSent}, {outPast, FileIgnore}, {outChanged, FileUpdate}, {outCreated, FileSuccess}, {outSkipped, FileSuccess},
		{outUpdateFailed, FilePending}, // phase 39b: the record is in OPERA Cloud
	} {
		if got := fileOutcome(c.o); got != c.want {
			t.Errorf("outcome %d: %s, want %s", c.o, got, c.want)
		}
	}
	f := newFileOutcomes([]string{"r.xml", "s.xml", "old.xml", "left.xml", "u.xml", "mixed.xml", "stay.xml"})
	f.noteEmbedded("r.xml", outFailed)
	// Phase 39b: a refused update waits (Pending): a record still to send keeps the file in the
	// folder, and a record not in OPERA Cloud (Failed) beats it.
	f.note("u.xml", outNotSent)
	f.note("u.xml", outUpdateFailed)
	f.note("mixed.xml", outUpdateFailed)
	f.note("mixed.xml", outFailed)
	f.note("stay.xml", outCreated)
	f.note("stay.xml", outUpdateFailed)
	f.note("s.xml", outWaiting)
	f.note("s.xml", outNotSent) // a record still to send keeps the file in the folder
	f.note("s.xml", outCreated)
	f.follow("s.xml", []string{"old.xml"})
	got := f.result()
	if got["r.xml"] != FilePending || got["s.xml"] != FileNotSent || got["old.xml"] != FileNotSent || got["left.xml"] != FileNotSent ||
		got["u.xml"] != FileNotSent || got["mixed.xml"] != FileFailed || got["stay.xml"] != FilePending {
		t.Errorf("files %v", got)
	}
	for _, c := range []struct {
		j    store.Job
		want string
	}{
		{store.Job{Status: store.Failed}, FileFailed},
		{store.Job{Status: store.Pending}, FileNotSent},
		{store.Job{Status: store.Pending, WaitingOn: "update"}, FilePending},
		{store.Job{Status: store.Waiting, WaitingOn: "block:G"}, FilePending},
		{store.Job{Status: store.Inflight}, FilePending},
	} {
		if got := stepFileOutcome(c.j); got != c.want {
			t.Errorf("step job %+v: %s, want %s", c.j, got, c.want)
		}
	}
}
