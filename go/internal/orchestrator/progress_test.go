package orchestrator

import (
	"context"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

// progressLog collects a post's stage, item and folder hooks (phase 41b).
type progressLog struct {
	mu      sync.Mutex
	order   []string       // the stages as they started
	totals  map[string]int // stage -> items it takes
	items   map[string]int // stage -> items finished
	stage   string
	folder  map[string]string // file -> group from its own record (live)
	embed   map[string]int    // profiles inside reservation files counted
	folders map[string]string // OnFolders
}

func watch(ctrl *Control) *progressLog {
	p := &progressLog{totals: map[string]int{}, items: map[string]int{}, folder: map[string]string{}, embed: map[string]int{}}
	ctrl.OnStage = func(s string, n int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.order, p.stage, p.totals[s] = append(p.order, s), s, n
	}
	ctrl.OnItem = func(it Item) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.items[p.stage]++
		if it.Embedded {
			p.embed[p.stage]++
			return
		}
		if it.File != "" {
			p.folder[it.File] = it.Folder
		}
	}
	ctrl.OnFolders = func(f map[string]string) { p.folders = f }
	return p
}

// TestPostStagesCountEveryItem (phase 41b, user 2026-11-27): every stage's count reaches its total,
// the guests inside reservation files included, so the bar moves while they are created; the
// folders sent at the end are the run's files.json.
func TestPostStagesCountEveryItem(t *testing.T) {
	ctrl := NewControl()
	p := watch(ctrl)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, newFakeCloud())
	opt.CreateEmbedded = true
	res, err := Post(WithControl(context.Background(), ctrl), sampleFiles(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.order) < 2 || p.order[0] != "profiles" {
		t.Fatalf("stages %v", p.order)
	}
	for s, n := range p.totals {
		if s != "steps" && p.items[s] != n {
			t.Errorf("stage %s: %d of %d items", s, p.items[s], n)
		}
	}
	if p.embed["profiles"] == 0 {
		t.Errorf("no profile inside a reservation file counted: %v", p.embed)
	}
	if !reflect.DeepEqual(p.folders, res.Files) {
		t.Errorf("folders at the end differ from files.json")
	}
	// Live Failed is final: the steps after the reservations only move a file to Pending.
	for f, g := range p.folder {
		if g == FileFailed && FolderGroup(res.Files[f]) != FileFailed {
			t.Errorf("%s: live Failed, final %s", f, res.Files[f])
		}
	}
}

// TestPostStagesWithLimit: the items a limit keeps back still count in their stage (no file).
func TestPostStagesWithLimit(t *testing.T) {
	ctrl := NewControl()
	p := watch(ctrl)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, newFakeCloud())
	opt.Limit = 1
	if _, err := Post(WithControl(context.Background(), ctrl), sampleFiles(t), opt); err != nil {
		t.Fatal(err)
	}
	for s, n := range p.totals {
		if s != "steps" && p.items[s] != n {
			t.Errorf("stage %s: %d of %d items", s, p.items[s], n)
		}
	}
	if len(p.folder) > 2 {
		t.Errorf("limit 1: %d files with a folder", len(p.folder))
	}
}

// TestRecordFolder: one record's group, by the rules of note and settleInCloud.
func TestRecordFolder(t *testing.T) {
	ok := jobResult{profile: outCreated, ar: outNone, routing: outNone, fixed: outNone, keywords: outNone, preferences: outNone, negotiated: outNone, commission: outNone, profileRouting: outNone}
	routing := ok
	routing.routing = outFailed
	waits := ok
	waits.profile = outWaiting
	for name, c := range map[string]struct {
		r    jobResult
		want string
	}{
		"created": {ok, FileSuccess}, "step refused": {routing, FilePending}, "waits": {waits, FilePending},
		"refused": {jobResult{profile: outFailed}, FileFailed}, "invalid": {jobResult{profile: outInvalid}, FileFailed},
		"update refused": {jobResult{profile: outUpdateFailed}, FilePending}, "set aside": {jobResult{profile: outChanged}, FilePending},
		"past": {jobResult{profile: outPast}, FilePending}, "not sent": {jobResult{profile: outNotSent}, ""},
	} {
		if got := recordFolder(c.r); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	for o, want := range map[string]string{FileSuccess: FileSuccess, FileFailed: FileFailed, FileFailedUpdate: FileFailed, FilePending: FilePending, FileUpdate: FilePending, FileIgnore: FilePending, FileNotSent: ""} {
		if got := FolderGroup(o); got != want {
			t.Errorf("FolderGroup(%s) = %q, want %q", o, got, want)
		}
	}
}
