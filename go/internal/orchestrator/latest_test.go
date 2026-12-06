package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

func profileMsg(v5, file string, label int64) profileSource {
	return profileSource{v5: v5, file: file, profile: &oxi.Profile{ResortProfileID: v5, Label: label}}
}

func blockMsg(code, file string, label int64) blockSource {
	return blockSource{code: code, file: file, block: &oxi.Block{Code: code, Label: label}}
}

// TestLatestProfiles: phase 59a. Per V5 profile ID the highest label is kept, then the later
// file name; the others are superseded, newest first, each with a warning naming the kept file.
// Profiles stay in the order their ID was first seen.
func TestLatestProfiles(t *testing.T) {
	kept, issues := latestProfiles([]profileSource{
		profileMsg("1", "p.100.xml", 100),
		profileMsg("2", "p.150.xml", 150),
		profileMsg("1", "p.300.xml", 300),
		profileMsg("1", "p.200.xml", 200),
		profileMsg("3", "z.xml", 50), // a higher label wins over a later name
		profileMsg("3", "a.xml", 60),
		profileMsg("4", "h.xml", 0), // no label: the later file name wins
		profileMsg("4", "g.xml", 0),
	})
	var got []string
	sup := map[string]string{}
	for _, k := range kept {
		got = append(got, k.v5+"="+k.file)
		sup[k.v5] = strings.Join(k.superseded, ",")
	}
	if strings.Join(got, " ") != "1=p.300.xml 2=p.150.xml 3=a.xml 4=h.xml" {
		t.Errorf("kept %v", got)
	}
	if sup["1"] != "p.200.xml,p.100.xml" || sup["2"] != "" || sup["3"] != "z.xml" || sup["4"] != "g.xml" {
		t.Errorf("superseded %v", sup)
	}
	if len(issues) != 4 {
		t.Fatalf("issues %+v", issues)
	}
	for _, i := range issues {
		if i.Severity != transform.SeverityWarning || i.Entity != store.EntityProfile {
			t.Errorf("issue %+v", i)
		}
	}
	want := olderWarning("profile", 100, "p.300.xml", 300)
	if want != "older message (OXI label 100) of the profile: not posted (Ignore); the newest message is p.300.xml (label 300)" {
		t.Fatalf("warning text %q", want)
	}
	if !hasIssue(issues, "p.100.xml", "1", want) {
		t.Errorf("no %q on p.100.xml: %+v", want, issues)
	}
}

// TestLatestBlocks: the same rule per block code; a block without a code is never grouped
// (its transform reports the missing code).
func TestLatestBlocks(t *testing.T) {
	kept, issues := latestBlocks([]blockSource{
		blockMsg("GRP1", "b.10.xml", 10),
		blockMsg("", "x.xml", 5),
		blockMsg("GRP1", "a.20.xml", 20),
		blockMsg("", "y.xml", 6),
	})
	var got []string
	for _, k := range kept {
		got = append(got, k.code+"="+k.file+"<"+strings.Join(k.superseded, ","))
	}
	if strings.Join(got, " ") != "GRP1=a.20.xml<b.10.xml =x.xml< =y.xml<" {
		t.Errorf("kept %v", got)
	}
	if len(issues) != 1 || !hasIssue(issues, "b.10.xml", "GRP1", olderWarning("block", 10, "a.20.xml", 20)) {
		t.Errorf("issues %+v", issues)
	}
}

// olderWarning is the warning expected on an older message of a profile or block.
func olderWarning(what string, label int64, newest string, newestLabel int64) string {
	return supersededIssue("", what, "", "", label, newest, newestLabel).Problem
}

func hasIssue(is []Issue, file, srcID, problem string) bool {
	for _, i := range is {
		if i.File == file && i.SrcID == srcID && i.Problem == problem {
			return true
		}
	}
	return false
}

// writeVersion writes src to dir/name with its OXI label set to label (the sample's label
// number replaced, or a Label line added after the XML declaration) and old replaced by new.
func writeVersion(t *testing.T, dir, name, src, kind, label, old, new string) string {
	t.Helper()
	b := src
	if i := strings.Index(b, "<?Label "); i >= 0 {
		end := strings.Index(b[i:], "?>") + i
		b = b[:i] + "<?Label AJM|" + kind + "|" + label + "|SUCCESS?>" + b[end+2:]
	} else {
		b = strings.Replace(b, "?>", "?><?Label AJM|"+kind+"|"+label+"|SUCCESS?>", 1)
	}
	if old != "" {
		if !strings.Contains(b, old) {
			t.Fatalf("%q not in the source of %s", old, name)
		}
		b = strings.Replace(b, old, new, 1)
	}
	f := filepath.Join(dir, name)
	if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// newestFiles writes two messages of profile 42467 and two of block TST130626X. The newer
// message of each has the higher label; for the block it also has the earlier file name, so
// the label decides, not the name.
func newestFiles(t *testing.T) (dir, oldProfile, newProfile, oldBlock, newBlock string) {
	t.Helper()
	dir = t.TempDir()
	p := string(mustRead(t, filepath.Join(testdata, "samples", "profile", "42467.xml")))
	oldProfile = writeVersion(t, dir, "ajm.profile.100.xml", p, "PROFILE", "100", "<nameSur>ZZ - Lost Interface Room</nameSur>", "<nameSur>Older Name</nameSur>")
	newProfile = writeVersion(t, dir, "ajm.profile.200.xml", p, "PROFILE", "200", "<nameSur>ZZ - Lost Interface Room</nameSur>", "<nameSur>Newer Name</nameSur>")
	newBlock = writeVersion(t, dir, "a.allotment.TST130626X.xml", testBlock, "ALLOTMENT", "300", "Test Group</inventoryBlockName>", "Newer Group</inventoryBlockName>")
	oldBlock = writeVersion(t, dir, "b.allotment.TST130626X.xml", testBlock, "ALLOTMENT", "250", "Test Group</inventoryBlockName>", "Older Group</inventoryBlockName>")
	return dir, oldProfile, newProfile, oldBlock, newBlock
}

// TestPostNewestProfileAndBlock: phase 59a acceptance. Two files of one profile and two of one
// block: the newest message of each is posted, once; the older file is a warning (no error),
// goes to Ignore (user, 2026-12-06) and counts as a file of its kind. A re-run sends nothing.
func TestPostNewestProfileAndBlock(t *testing.T) {
	ctx := context.Background()
	_, oldP, newP, oldB, newB := newestFiles(t)
	files := []string{oldP, newP, oldB, newB}
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if errs := errorsOf(res.Problems); len(errs) != 0 {
		t.Fatalf("errors %v", errs)
	}
	var sent42467 []string
	for _, s := range cloud.profileSent {
		if strings.Contains(s[1], "Older Name") || strings.Contains(s[1], "Newer Name") {
			sent42467 = append(sent42467, s[1])
		}
	}
	if len(sent42467) != 1 || !strings.Contains(sent42467[0], "Newer Name") {
		t.Errorf("profile 42467 sent %d times, want once from the newest: %v", len(sent42467), sent42467)
	}
	if res.Blocks == nil || res.Blocks.Created != 1 || cloud.blockCreates != 1 ||
		!strings.Contains(cloud.blockBodies[0], "Newer Group") || strings.Contains(cloud.blockBodies[0], "Older Group") {
		t.Errorf("blocks %+v, %d creates: %v", res.Blocks, cloud.blockCreates, cloud.blockBodies)
	}
	want := map[string]string{oldP: FileIgnore, newP: FileSuccess, oldB: FileIgnore, newB: FileSuccess}
	for f, o := range want {
		if res.Files[f] != o {
			t.Errorf("%s: %s, want %s", filepath.Base(f), res.Files[f], o)
		}
	}
	if !hasIssue(res.Problems, oldP, "42467", olderWarning("profile", 100, newP, 200)) ||
		!hasIssue(res.Problems, oldB, "TST130626X", olderWarning("block", 250, newB, 300)) {
		t.Errorf("superseded warnings missing: %+v", res.Problems)
	}
	// Each version is a file of its kind in the kind counts: Ignore is in the pending group.
	if k := res.FileKinds[store.EntityProfile]; k == nil || k.Success != 1 || k.Pending != 1 {
		t.Errorf("profile file kinds %+v", k)
	}
	if k := res.FileKinds[store.EntityBlock]; k == nil || k.Success != 1 || k.Pending != 1 {
		t.Errorf("block file kinds %+v", k)
	}

	creates, blockCreates := cloud.creates, cloud.blockCreates
	again, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if cloud.creates != creates || cloud.blockCreates != blockCreates || again.Blocks.Skipped != 1 {
		t.Errorf("re-run sent: %d profile and %d block creates, blocks %+v", cloud.creates-creates, cloud.blockCreates-blockCreates, again.Blocks)
	}
	for f, o := range want {
		if again.Files[f] != o {
			t.Errorf("re-run %s: %s, want %s", filepath.Base(f), again.Files[f], o)
		}
	}
}

// TestPostNewestProfileInvalid: the newest message has an error, so nothing is posted; the
// older, valid file is not posted in its place: Ignore, never next to the newest in Failed,
// where it could be moved back and posted alone.
func TestPostNewestProfileInvalid(t *testing.T) {
	dir := t.TempDir()
	p := string(mustRead(t, filepath.Join(testdata, "samples", "profile", "42467.xml")))
	older := writeVersion(t, dir, "ajm.profile.100.xml", p, "PROFILE", "100", "", "")
	newer := writeVersion(t, dir, "ajm.profile.200.xml", p, "PROFILE", "200", "<nameSur>ZZ - Lost Interface Room</nameSur>", "<nameSur>"+strings.Repeat("n", 41)+"</nameSur>")
	cloud := newFakeCloud()
	res, err := Post(context.Background(), []string{older, newer}, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Profiles.Invalid != 1 || cloud.creates != 0 {
		t.Fatalf("profiles %+v, %d creates", res.Profiles, cloud.creates)
	}
	if res.Files[newer] != FileFailed || res.Files[older] != FileIgnore {
		t.Errorf("newest %s, older %s: want Failed and Ignore", res.Files[newer], res.Files[older])
	}
}

// TestPlanNewestProfileAndBlock: the dry run plans the same files as the post.
func TestPlanNewestProfileAndBlock(t *testing.T) {
	_, oldP, newP, oldB, newB := newestFiles(t)
	o := postOptions(t, nil, nil)
	plan, err := BuildPlan(context.Background(), []string{oldP, newP, oldB, newB},
		Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	var profileFrom, blockFrom []string
	for _, r := range plan.Requests {
		switch {
		case r.Entity == store.EntityProfile && r.SrcID == "42467":
			profileFrom = append(profileFrom, r.File)
		case r.Entity == store.EntityBlock && r.Operation == "postBlock":
			blockFrom = append(blockFrom, r.File)
			if raw := mustJSON(t, r.Body); !strings.Contains(raw, "Newer Group") {
				t.Errorf("planned block body: %.300s", raw)
			}
		}
	}
	if strings.Join(profileFrom, ",") != newP || strings.Join(blockFrom, ",") != newB {
		t.Errorf("profile planned from %v, block from %v", profileFrom, blockFrom)
	}
	if plan.ErrorCount() != 0 || !hasIssue(plan.Problems, oldP, "42467", olderWarning("profile", 100, newP, 200)) ||
		!hasIssue(plan.Problems, oldB, "TST130626X", olderWarning("block", 250, newB, 300)) {
		t.Errorf("problems %+v", plan.Problems)
	}
}

// TestChangedFilesSuperseded: Update changed records = No. A profile and a block in OPERA Cloud
// whose export changed: the newest file is set aside to UPDATE; the older one leaves the run
// with it, with its warning, for Ignore (left in the run alone, it would be posted).
func TestChangedFilesSuperseded(t *testing.T) {
	ctx := context.Background()
	_, oldP, newP, oldB, newB := newestFiles(t)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	doneOlder(t, st, store.EntityProfile, "42467", oldP)
	doneOlder(t, st, store.EntityBlock, "TST130626X", oldB)
	got, older := ChangedFiles(ctx, st, []string{oldP, newP, oldB, newB}, options(t, 1, nil).Reservation)
	if len(got) != 2 || !strings.Contains(got[newP], "profile 42467") || !strings.Contains(got[newB], "block TST130626X") {
		t.Errorf("set aside %v", got)
	}
	if len(older) != 2 || !hasIssue(older, oldP, "42467", olderWarning("profile", 100, newP, 200)) ||
		!hasIssue(older, oldB, "TST130626X", olderWarning("block", 250, newB, 300)) {
		t.Errorf("older %+v", older)
	}
}

// TestPostNewestSetAside: the same in the post and the dry run. Nothing is sent for the profile
// or the block; the newest files go to UPDATE, the older ones to Ignore.
func TestPostNewestSetAside(t *testing.T) {
	ctx := context.Background()
	_, oldP, newP, oldB, newB := newestFiles(t)
	files := []string{oldP, newP, oldB, newB}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	doneOlder(t, st, store.EntityProfile, "42467", oldP)
	doneOlder(t, st, store.EntityBlock, "TST130626X", oldB)
	cloud := newFakeCloud()
	opt := postOptions(t, st, cloud) // UpdateChanged off
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if cloud.creates != 0 || cloud.blockCreates != 0 || len(cloud.profilePutBodies) != 0 || res.Changed != 2 {
		t.Errorf("sent %d profile creates, %d block creates, %d profile puts; changed %d", cloud.creates, cloud.blockCreates, len(cloud.profilePutBodies), res.Changed)
	}
	want := map[string]string{oldP: FileIgnore, newP: FileUpdate, oldB: FileIgnore, newB: FileUpdate}
	for f, o := range want {
		if res.Files[f] != o {
			t.Errorf("%s: %s, want %s", filepath.Base(f), res.Files[f], o)
		}
	}
	if !hasIssue(res.Problems, oldP, "42467", olderWarning("profile", 100, newP, 200)) ||
		!hasIssue(res.Problems, oldB, "TST130626X", olderWarning("block", 250, newB, 300)) {
		t.Errorf("older warnings missing: %+v", res.Problems)
	}

	plan, err := BuildPlan(ctx, files, Options{CreateEmbedded: true, Profile: opt.Profile, Reservation: opt.Reservation, Block: opt.Block, Workers: 2, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range plan.Requests {
		if r.SrcID == "42467" || r.SrcID == "TST130626X" {
			t.Errorf("planned %s %s from %s", r.Operation, r.SrcID, filepath.Base(r.File))
		}
	}
	if plan.Changed != 2 || !hasIssue(plan.Problems, oldP, "42467", olderWarning("profile", 100, newP, 200)) {
		t.Errorf("dry run changed %d, problems %+v", plan.Changed, plan.Problems)
	}
}
