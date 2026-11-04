package transform

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/oxi"
)

// uatPairs are three of the profile links crmcfg getProfileRelationships returned on UAT
// 2026-11-04, in its shape (catalogue snapshot of relationshipPairs).
const uatPairs = `{"items": [
  {"code": "COMPANY|ACCOUNT|D|CONTACT", "description": "Employer|Employee"},
  {"code": "COMPANY|C-MASTER|COMPANY|C-SUB", "description": "Company Master|Company Subsidiary"},
  {"code": "D|PARENT|D|CHILD", "description": "Parent|Child"}
], "list": "relationshipPairs", "source": "cloud"}`

// withRelationPairs returns opt with the golden catalogue plus the relationship pairs (pairs "" =
// a catalogue without them, as an older snapshot).
func withRelationPairs(t *testing.T, opt ProfileOptions, pairs string) ProfileOptions {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(testdataDir, "catalogue")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, catalogue.ListRelationshipPairs+".json")
	if pairs == "" {
		os.Remove(path) // a snapshot taken before the list existed
	} else if err := os.WriteFile(path, []byte(pairs), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt.Resolver.Catalogue = cat
	return opt
}

func relation(code, typ, target, primary string) oxi.Relation {
	return oxi.Relation{Relation: code, RelatedType: typ, RelatedSourceID: target, Primary: primary, RelatedDestID: "161910575"}
}

func withRelations(p *oxi.Profile, id string, rs ...oxi.Relation) *oxi.Profile {
	p.ResortProfileID = id
	p.Relationships = []oxi.Relationship{{DestinationSystem: "ORS", Relations: rs}}
	return p
}

// TestProfileRelationships (phase 17s): the two relations of the EH export. The V5 code is the
// source's own role; the other side and both descriptions come from the cloud pair, turned when
// the code is the pair's "to" side.
func TestProfileRelationships(t *testing.T) {
	opt := withRelationPairs(t, goldenOptions(t), uatPairs)
	contact := withRelations(&oxi.Profile{ProfileType: "CONTACT", IndividualName: &oxi.IndividualName{NameSur: "Nguyen"}}, "364836",
		relation("CONTACT", "CORPORATE", "364835", "1"))
	links, ps := ProfileRelationships(contact, opt)
	want := []ProfileLink{{TargetV5: "364835", Body: RelationshipBody{Relationship: RelationshipCriteria{
		Primary: "true", SourceRelation: "CONTACT",
		TargetProfileType: "Company", TargetRelation: "ACCOUNT",
	}}}}
	if !reflect.DeepEqual(links, want) || len(ps) != 0 {
		t.Errorf("contact: links %+v problems %+v, want %+v", links, ps, want)
	}

	master := withRelations(company("CORPORATE"), "24478", relation("C-MASTER", "CORPORATE", "14698", "0"))
	links, ps = ProfileRelationships(master, opt)
	want = []ProfileLink{{TargetV5: "14698", Body: RelationshipBody{Relationship: RelationshipCriteria{
		Primary: "false", SourceRelation: "C-MASTER",
		TargetProfileType: "Company", TargetRelation: "C-SUB",
	}}}}
	if !reflect.DeepEqual(links, want) || len(ps) != 0 {
		t.Errorf("company: links %+v problems %+v, want %+v", links, ps, want)
	}
}

// TestProfileRelationshipsMapped: ProfileRelationshipsMapping is read before the same code.
func TestProfileRelationshipsMapped(t *testing.T) {
	opt := withFile(t, withRelationPairs(t, goldenOptions(t), uatPairs), "ProfileRelationshipsMapping", "", `{"CONTACT": ["EMPLOYEE"]}`)
	p := withRelations(&oxi.Profile{ProfileType: "GUEST"}, "1", relation("EMPLOYEE", "COMPANY", "2", "0"))
	links, ps := ProfileRelationships(p, opt)
	if len(links) != 1 || links[0].Body.Relationship.SourceRelation != "CONTACT" || links[0].Body.Relationship.TargetRelation != "ACCOUNT" || len(ps) != 0 {
		t.Errorf("links %+v problems %+v", links, ps)
	}
}

// TestProfileRelationshipsLeftOut: every relation that cannot be resolved is a warning, never an
// error (the profile is still posted), and is not sent; repeats and links to itself are dropped.
func TestProfileRelationshipsLeftOut(t *testing.T) {
	opt := withRelationPairs(t, goldenOptions(t), uatPairs)
	p := withRelations(&oxi.Profile{ProfileType: "CONTACT"}, "10",
		relation("NOSUCH", "CORPORATE", "11", "0"),  // 1 unmapped, not in the cloud
		relation("CONTACT", "ALIEN", "12", "0"),     // 2 unknown related type
		relation("CONTACT", "TRAVEL", "13", "0"),    // 3 no pair CONTACT between D and TRAVEL_AGENT
		relation("CONTACT", "CORPORATE", "", "0"),   // 4 no other profile
		relation("CONTACT", "CORPORATE", "14", "1"), // 5 sent
		relation("CONTACT", "CORPORATE", "14", "1"), // 6 the same again
		relation("CONTACT", "CORPORATE", "10", "0"), // 7 itself
	)
	links, ps := ProfileRelationships(p, opt)
	if len(links) != 1 || links[0].TargetV5 != "14" {
		t.Errorf("links = %+v, want only the one to 14", links)
	}
	if HasErrors(ps) {
		t.Errorf("no relationship problem may block the profile: %+v", ps)
	}
	for _, field := range []string{
		"Relationships/Relation[1]/@relation", "Relationships/Relation[2]/relatedToObjectType",
		"Relationships/Relation[3]", "Relationships/Relation[4]/relatedToObjectSourceId",
	} {
		if findProblem(ps, field) == nil {
			t.Errorf("no warning on %s: %+v", field, ps)
		}
	}
	if len(ps) != 4 {
		t.Errorf("%d problems, want 4: %+v", len(ps), ps)
	}

	group := withRelations(company("GROUP"), "20", relation("ACCOUNT", "CORPORATE", "21", "0"))
	if links, ps := ProfileRelationships(group, opt); len(links) != 0 || len(ps) != 1 || !strings.Contains(ps[0].Problem, "GROUP profile has no relationships") {
		t.Errorf("group: links %+v problems %+v", links, ps)
	}
}

// TestProfileRelationshipsNoPairs: a catalogue without the pairs (a snapshot older than phase
// 17s) cannot give the other side's code: warning, nothing sent.
func TestProfileRelationshipsNoPairs(t *testing.T) {
	opt := withRelationPairs(t, goldenOptions(t), "")
	p := withRelations(&oxi.Profile{ProfileType: "CONTACT"}, "1", relation("CONTACT", "CORPORATE", "2", "1"))
	opt = withFile(t, opt, "ProfileRelationshipsMapping", "", `{"CONTACT": ["CONTACT"]}`)
	links, ps := ProfileRelationships(p, opt)
	if len(links) != 0 || len(ps) != 1 || !strings.Contains(ps[0].Problem, "no relationship pairs") {
		t.Errorf("links %+v problems %+v", links, ps)
	}
}

// TestProfileBodyCarriesRelationships: the create body has them (not as JSON) and reports their
// problems, so validate shows them.
func TestProfileBodyCarriesRelationships(t *testing.T) {
	opt := withRelationPairs(t, goldenOptions(t), uatPairs)
	p := withRelations(&oxi.Profile{ProfileType: "CONTACT", IndividualName: &oxi.IndividualName{NameSur: "Nguyen"}}, "1",
		relation("CONTACT", "CORPORATE", "2", "1"), relation("NOSUCH", "CORPORATE", "3", "0"))
	body, ps := Profile(p, opt)
	if body == nil || len(body.Relationships) != 1 || findProblem(ps, "Relationships/Relation[2]/@relation") == nil {
		t.Fatalf("body %+v problems %+v", body, ps)
	}
}
