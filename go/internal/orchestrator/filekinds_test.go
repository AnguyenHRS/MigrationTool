package orchestrator

import (
	"context"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/ohip"
)

// TestFileKinds (phase 39c, 41b): each file counts once, under the kind of its own record, in the
// group of the folder it goes to; the guest profile inside a reservation file is not counted, so
// the kinds add up to the files processed.
func TestFileKinds(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.resErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "There are no more rooms available"}, false
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.Workers = 1
	files := copyReservations(t, "30081651", "29525401")
	res, _ := Post(ctx, files, opt)
	if res.FilesProcessed != 2 || len(res.FileKinds) != 1 || *res.FileKinds["reservation"] != (FileKindCounts{Success: 1, Failed: 1}) {
		t.Errorf("first post: %d files, %v", res.FilesProcessed, kindsOf(res))
	}
	// Next post: the created one is in OPERA Cloud already, the refused one is created now.
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.FilesProcessed != 2 || *res.FileKinds["reservation"] != (FileKindCounts{Success: 2}) {
		t.Errorf("second post: %d files, %v", res.FilesProcessed, kindsOf(res))
	}
	// A refused step of a created record: its file waits in Pending (39b), and is counted there.
	cloud2 := &routingRefused{fakeCloud: newFakeCloud(), pmsid: "29525401"}
	st2 := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "29525401"), postOptions(t, st2, cloud2))
	if res.FilesProcessed != 1 || *res.FileKinds["reservation"] != (FileKindCounts{Pending: 1}) || res.Files[files0(res)] != FilePending {
		t.Errorf("refused routing: %d files, %v", res.FilesProcessed, kindsOf(res))
	}
}

// files0 is the only file of a run.
func files0(r *PostResult) string {
	for f := range r.Files {
		return f
	}
	return ""
}

func kindsOf(r *PostResult) map[string]FileKindCounts {
	out := map[string]FileKindCounts{}
	for k, v := range r.FileKinds {
		out[k] = *v
	}
	return out
}

func TestKindOfName(t *testing.T) {
	for name, want := range map[string]string{
		"psmcq.reservation.27940222.xml": "reservation", "hrssg.allotment.SHU210427X.xml": "block",
		"x.profile.15470.xml": "profile", "broken.xml": "other",
	} {
		if got := kindOfName(filepath.Join("dir", name)); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}
