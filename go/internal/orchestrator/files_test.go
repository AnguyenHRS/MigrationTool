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
// (the reservation is in the cloud, only an extra step failed, decisions.md 2026-11-06);
// one posted before its block, its link waiting, is Pending; a file that cannot be read is
// Pending; a re-run of a done file is Success.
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
	if len(res.Files) != 3 || res.Files[bad] != FilePending {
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
