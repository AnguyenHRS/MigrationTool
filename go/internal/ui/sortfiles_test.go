package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/store"
)

// TestSortFolder (decisions.md 2026-11-24): each file of the run goes to the subfolder of its
// outcome and a file not sent stays; a file of Failed or Pending whose create was posted from
// that version and whose jobs are all done goes to Success; one with an open job, without a
// job, or of another version stays. Phase 37f: a refused update goes to UPDATE (Failed_update in
// 37c), and a file there settles once its update is done (its job keeps the body's hash, not the
// file's); a file left in the legacy Failed_update settles the same way.
func TestSortFolder(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	in := func(name string) string { return filepath.Join(dir, name) }
	for _, n := range []string{"ok.xml", "bad.xml", "wait.xml", "past.xml", "changed.xml", "left.xml", "upd.xml"} {
		writeFile(t, in(n))
	}
	writeFile(t, filepath.Join(dir, "Failed", "fixed.xml"))   // its AR account done since
	writeFile(t, filepath.Join(dir, "Pending", "linked.xml")) // its block link done since
	writeFile(t, filepath.Join(dir, "Failed", "open.xml"))    // its preferences still failed
	writeFile(t, filepath.Join(dir, "Failed", "never.xml"))   // invalid, no job
	writeFile(t, filepath.Join(dir, "Failed", "newer.xml"))   // a changed export, invalid
	os.WriteFile(filepath.Join(dir, "Failed", "newer.xml"), []byte("<x>v2</x>"), 0o644)
	writeFile(t, filepath.Join(dir, "UPDATE", "sent.xml"))          // its update sent since
	writeFile(t, filepath.Join(dir, "UPDATE", "still.xml"))         // its update still refused
	writeFile(t, filepath.Join(dir, "Failed_update", "legacy.xml")) // sorted before 37f, its update sent since
	os.WriteFile(filepath.Join(dir, "UPDATE", "sent.xml"), []byte("<x>v2</x>"), 0o644)

	storePath := filepath.Join(t.TempDir(), "store.db")
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256File(in("ok.xml")) // every test file but newer.xml holds the same bytes
	job := func(src, step, file string, done bool) {
		j, _ := st.Enqueue(ctx, store.EntityProfile, src, step, file, h)
		j, _ = st.Begin(ctx, j)
		if done {
			st.Done(ctx, j, "1"+src)
		} else {
			st.Fail(ctx, j, "refused")
		}
	}
	job("1", store.StepCreate, in("fixed.xml"), true)
	job("1", store.StepARAccount, in("fixed.xml"), true)
	job("2", store.StepCreate, in("linked.xml"), true)
	job("2", store.StepBlockLink, in("linked.xml"), true)
	job("3", store.StepCreate, in("open.xml"), true)
	job("3", store.StepPreferences, in("open.xml"), false)
	job("4", store.StepCreate, in("newer.xml"), true) // posted from v1 (hash h)
	job("5", store.StepCreate, in("sent.xml"), true)  // created from v1, updated from v2
	job("6", store.StepCreate, in("still.xml"), true)
	job("7", store.StepCreate, in("legacy.xml"), true)
	update := func(src, file string, done bool) {
		j, _ := st.Requeue(ctx, store.EntityProfile, src, store.StepUpdate, file, "bodyhash", 0)
		j, _ = st.Begin(ctx, j)
		if done {
			st.Done(ctx, j, "1"+src)
		} else {
			st.Fail(ctx, j, "refused")
		}
	}
	update("5", in("sent.xml"), true)
	update("6", in("still.xml"), false)
	update("7", in("legacy.xml"), true)
	st.Close()

	outcomes := map[string]string{
		in("ok.xml"): "Success", in("bad.xml"): "Failed", in("wait.xml"): "Pending", in("past.xml"): "Ignore",
		in("changed.xml"): "Update", in("left.xml"): "NotSent", filepath.Join(t.TempDir(), "other.xml"): "Failed",
		in("upd.xml"): "FailedUpdate",
	}
	if n := unsortedFiles(dir, ""); n != 0 {
		t.Errorf("no run: %d unsorted", n)
	}
	r, err := sortFolder(dir, outcomes, storePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	for sub, name := range map[string]string{"Success": "ok.xml", "Failed": "bad.xml", "Pending": "wait.xml", "Ignore": "past.xml"} {
		if len(r.Moved[sub]) != 1 || !fileExists(filepath.Join(dir, sub, name)) {
			t.Errorf("%s: %v", sub, r.Moved[sub])
		}
	}
	// A changed file set aside and a refused update both go to UPDATE; nothing new to Failed_update.
	if len(r.Moved["UPDATE"]) != 2 || !fileExists(filepath.Join(dir, "UPDATE", "changed.xml")) || !fileExists(filepath.Join(dir, "UPDATE", "upd.xml")) ||
		len(r.Moved["Failed_update"]) != 0 {
		t.Errorf("UPDATE %v, Failed_update %v", r.Moved["UPDATE"], r.Moved["Failed_update"])
	}
	if len(r.Left) != 1 || !fileExists(in("left.xml")) {
		t.Errorf("left %v", r.Left)
	}
	if len(r.Settled) != 4 || !fileExists(filepath.Join(dir, "Success", "fixed.xml")) || !fileExists(filepath.Join(dir, "Success", "linked.xml")) ||
		!fileExists(filepath.Join(dir, "Success", "sent.xml")) || !fileExists(filepath.Join(dir, "Success", "legacy.xml")) ||
		!fileExists(filepath.Join(dir, "UPDATE", "still.xml")) {
		t.Errorf("settled %v", r.Settled)
	}
	for _, f := range []string{"open.xml", "never.xml", "newer.xml"} {
		if !fileExists(filepath.Join(dir, "Failed", f)) {
			t.Errorf("%s left Failed", f)
		}
	}
}

// TestUnsortedFiles: a run not marked sorted counts its files still in the folder that have a
// subfolder; the mark (written by a sort or a restore) ends the offer.
func TestUnsortedFiles(t *testing.T) {
	dir, run := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(dir, "a.xml"))
	writeFile(t, filepath.Join(dir, "b.xml"))
	os.WriteFile(filepath.Join(run, "files.json"), []byte(`{"`+filepath.ToSlash(filepath.Join(dir, "a.xml"))+`":"Failed","`+
		filepath.ToSlash(filepath.Join(dir, "b.xml"))+`":"NotSent","`+filepath.ToSlash(filepath.Join(dir, "gone.xml"))+`":"Success"}`), 0o644)
	if n := unsortedFiles(dir, run); n != 1 {
		t.Errorf("unsorted %d", n)
	}
	markSorted(run)
	if n := unsortedFiles(dir, run); n != 0 {
		t.Errorf("after the mark: %d", n)
	}
}

// TestRestoreFromPending: UPDATE (phase 37f), Pending and the legacy Failed_update files are
// listed after Failed, in that order, and come back like them.
func TestRestoreFromPending(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Pending", "w.xml"))
	writeFile(t, filepath.Join(dir, "Failed", "f.xml"))
	writeFile(t, filepath.Join(dir, "UPDATE", "u.xml"))
	writeFile(t, filepath.Join(dir, "Failed_update", "old.xml"))
	got, err := failedFilesIn(dir, nil)
	if err != nil || len(got) != 4 || got[0].Folder != "Failed" || got[1].Folder != "UPDATE" || got[2].Folder != "Pending" || got[2].Name != "w.xml" ||
		got[3].Folder != "Failed_update" {
		t.Fatalf("files %+v %v", got, err)
	}
	moved, err := restoreFailed(dir, []string{got[1].Path, got[2].Path, got[3].Path})
	if err != nil || len(moved) != 3 || !fileExists(filepath.Join(dir, "w.xml")) || !fileExists(filepath.Join(dir, "u.xml")) || !fileExists(filepath.Join(dir, "old.xml")) {
		t.Errorf("restore %v %v", moved, err)
	}
}
