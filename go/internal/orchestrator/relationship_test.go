package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// relationPairs is part of what crmcfg getProfileRelationships returned on UAT 2026-11-04.
const relationPairs = `{"items": [
  {"code": "COMPANY|ACCOUNT|D|CONTACT", "description": "Employer|Employee"},
  {"code": "COMPANY|C-MASTER|COMPANY|C-SUB", "description": "Company Master|Company Subsidiary"}
], "list": "relationshipPairs", "source": "cloud"}`

// withRelationshipPairs gives opt the golden catalogue plus the relationship pairs.
func withRelationshipPairs(t *testing.T, opt Options) Options {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(testdata, "catalogue")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, e.Name()), string(data))
	}
	writeTestFile(t, filepath.Join(dir, catalogue.ListRelationshipPairs+".json"), relationPairs)
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt.Profile.Resolver.Catalogue = cat
	opt.Reservation.Resolver.Catalogue = cat
	opt.Block.Resolver.Catalogue = cat
	return opt
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// relProfile is a minimal profile export (masked: made-up names) with one relation.
func relProfile(typ, id, name, relation, relatedType, related string) string {
	rel := ""
	if relation != "" {
		rel = `<Relationships><Relationship xmlns="relationship.fidelio.3.0" destinationSystem="ORS"><Relations><Relation relation="` + relation + `">` +
			`<relatedToObjectType>` + relatedType + `</relatedToObjectType><relatedToObjectSourceId>` + related + `</relatedToObjectSourceId>` +
			`<relatedToObjectDestId>99351963</relatedToObjectDestId><primaryRelation>1</primaryRelation></Relation></Relations></Relationship></Relationships>`
	}
	return `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="` + typ + `">` +
		`<IndividualName><nameSur>` + name + `</nameSur></IndividualName>` + rel +
		`<mfResort>AJM</mfResort><mfResortProfileID>` + id + `</mfResortProfileID></Profile>`
}

// TestDryRunRelationships (phase 17s): a relation to a profile of the same run is planned after
// both creates, with both IDs as placeholders; one to a profile that is neither in the run nor
// done waits (warning, no request).
func TestDryRunRelationships(t *testing.T) {
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "contact.xml"), filepath.Join(dir, "company.xml"), filepath.Join(dir, "master.xml")}
	writeTestFile(t, files[0], relProfile("CONTACT", "364836", "Tester", "CONTACT", "CORPORATE", "364835"))
	writeTestFile(t, files[1], relProfile("CORPORATE", "364835", "Example Factory", "", "", ""))
	writeTestFile(t, files[2], relProfile("CORPORATE", "24478", "Example Holding", "C-MASTER", "CORPORATE", "14698"))

	plan, err := BuildPlan(context.Background(), files, withRelationshipPairs(t, options(t, 2, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var rels []Request
	lastCreate := 0
	for _, r := range plan.Requests {
		switch r.Operation {
		case "postProfileRelationship":
			rels = append(rels, r)
		case "postProfile", "postCompanyProfile":
			lastCreate = r.Seq
		}
	}
	if len(rels) != 1 {
		t.Fatalf("relationship requests = %+v", rels)
	}
	r := rels[0]
	if r.SrcID != "364836" || r.Method != "POST" || r.Path != "/crm/v1/profiles/{{profile:364836}}/relationships/{{profile:364835}}" || r.Seq < lastCreate {
		t.Errorf("request %+v (last create %d)", r, lastCreate)
	}
	want := transform.RelationshipBody{Relationship: transform.RelationshipCriteria{
		Primary: "true", SourceRelation: "CONTACT",
		TargetProfileType: "Company", TargetRelation: "ACCOUNT",
	}}
	if r.Body != want {
		t.Errorf("body %+v, want %+v", r.Body, want)
	}
	waits := 0
	for _, p := range plan.Problems {
		if p.Field == "Relationships" {
			waits++
			if p.SrcID != "24478" || p.Code != "14698" || p.Severity != transform.SeverityPending || p.Entity != store.EntityProfile {
				t.Errorf("waiting problem %+v", p)
			}
		}
	}
	if waits != 1 {
		t.Errorf("%d waiting problems: %+v", waits, plan.Problems)
	}
}

// relFiles writes the four profiles of the EH export's two relationships (made-up names), each
// relationship on both of its profiles as V5 exports it. Without sub, 14698 is left out.
func relFiles(t *testing.T, dir string, sub bool) []string {
	t.Helper()
	files := map[string]string{
		"a-contact.xml": relProfile("CONTACT", "364836", "Tester", "CONTACT", "CORPORATE", "364835"),
		"b-company.xml": strings.Replace(relProfile("CORPORATE", "364835", "Example Factory", "ACCOUNT", "CONTACT", "364836"), "<primaryRelation>1<", "<primaryRelation>0<", 1),
		"c-master.xml":  strings.Replace(relProfile("CORPORATE", "24478", "Example Holding", "C-MASTER", "CORPORATE", "14698"), "<primaryRelation>1<", "<primaryRelation>0<", 1),
	}
	if sub {
		files["d-sub.xml"] = strings.Replace(relProfile("CORPORATE", "14698", "Example Steel", "C-SUB", "CORPORATE", "24478"), "<primaryRelation>1<", "<primaryRelation>0<", 1)
	}
	var out []string
	for name, content := range files {
		path := filepath.Join(dir, name)
		writeTestFile(t, path, content)
		out = append(out, path)
	}
	return out
}

func relPostOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	opt := postOptions(t, st, cloud)
	o := withRelationshipPairs(t, Options{CreateEmbedded: true, Profile: opt.Profile, Reservation: opt.Reservation, Block: opt.Block})
	opt.Profile, opt.Reservation, opt.Block = o.Profile, o.Reservation, o.Block
	return opt
}

// TestPostRelationships (phase 17t): one post per pair, from the primary side; a relationship
// whose other profile is missing waits and is posted once it exists; re-runs, also with a fresh
// store, send nothing (read before the post finds both sides).
func TestPostRelationships(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	files := relFiles(t, dir, false)

	res, err := Post(ctx, files, relPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	contact, _, _ := st.DstID(ctx, store.EntityProfile, "364836")
	company, _, _ := st.DstID(ctx, store.EntityProfile, "364835")
	if res.Relationships == nil || *res.Relationships != (ARCounts{Created: 1, Waiting: 1}) || cloud.relPosts != 1 {
		t.Fatalf("run 1: %+v, %d posts; %v", res.Relationships, cloud.relPosts, errorsOf(res.Problems))
	}
	if !slices.Equal(cloud.relations[contact], []ohip.RelationshipKey{{ProfileID: company, SourceRelation: "CONTACT", TargetRelation: "ACCOUNT"}}) {
		t.Errorf("sent from the contact (primary): %v", cloud.relations)
	}
	if j, _, _ := st.Get(ctx, store.EntityProfile, "364836>364835", store.StepRelationships); j.Status != store.Done || j.DstID != contact+">"+company {
		t.Errorf("contact job %+v", j)
	}
	if j, _, _ := st.Get(ctx, store.EntityProfile, "24478>14698", store.StepRelationships); j.Status != store.Waiting || j.WaitingOn != "14698" {
		t.Errorf("master job %+v", j)
	}
	if res.Files[filepath.Join(dir, "c-master.xml")] != FilePending || !hasProblem(res.Problems, "waits for profile 14698") {
		t.Errorf("waiting file %v, problems %v", res.Files, res.Problems)
	}

	files = relFiles(t, dir, true)
	res, _ = Post(ctx, files, relPostOptions(t, st, cloud))
	master, _, _ := st.DstID(ctx, store.EntityProfile, "24478")
	sub, _, _ := st.DstID(ctx, store.EntityProfile, "14698")
	if *res.Relationships != (ARCounts{Created: 1, Existing: 1}) || cloud.relPosts != 2 {
		t.Fatalf("run 2: %+v, %d posts; %v", res.Relationships, cloud.relPosts, errorsOf(res.Problems))
	}
	if !slices.Equal(cloud.relations[sub], []ohip.RelationshipKey{{ProfileID: master, SourceRelation: "C-SUB", TargetRelation: "C-MASTER"}}) {
		t.Errorf("master/subsidiary: %v", cloud.relations)
	}

	res, _ = Post(ctx, files, relPostOptions(t, st, cloud))
	if *res.Relationships != (ARCounts{Existing: 2}) || cloud.relPosts != 2 {
		t.Errorf("run 3: %+v, %d posts", res.Relationships, cloud.relPosts)
	}
	fresh := openStore(t, filepath.Join(dir, "fresh.db"))
	res, _ = Post(ctx, files, relPostOptions(t, fresh, cloud))
	if *res.Relationships != (ARCounts{Existing: 2}) || cloud.relPosts != 2 {
		t.Errorf("fresh store: %+v, %d posts; %v", res.Relationships, cloud.relPosts, errorsOf(res.Problems))
	}
}

// TestPostRelationshipAnswers: a lost answer is unfinished and found on the next run; a post
// OHIP accepts without storing it fails on the read-back.
func TestPostRelationshipAnswers(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.relErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	files := relFiles(t, dir, true)
	res, _ := Post(ctx, files, relPostOptions(t, st, cloud))
	if *res.Relationships != (ARCounts{Unfinished: 2}) || cloud.relPosts != 2 {
		t.Fatalf("lost answers: %+v, %d posts", res.Relationships, cloud.relPosts)
	}
	cloud.relErr = nil
	res, _ = Post(ctx, files, relPostOptions(t, st, cloud))
	if *res.Relationships != (ARCounts{Existing: 2}) || cloud.relPosts != 2 {
		t.Errorf("next run: %+v, %d posts", res.Relationships, cloud.relPosts)
	}

	cloud = newFakeCloud()
	cloud.relDrop = true
	st = openStore(t, filepath.Join(dir, "drop.db"))
	res, _ = Post(ctx, relFiles(t, t.TempDir(), true), relPostOptions(t, st, cloud))
	if *res.Relationships != (ARCounts{Failed: 2}) || !hasProblem(res.Problems, "accepted by OHIP but is not on profile") {
		t.Errorf("not stored: %+v %v", res.Relationships, errorsOf(res.Problems))
	}
}
