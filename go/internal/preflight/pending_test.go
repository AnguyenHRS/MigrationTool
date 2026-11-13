package preflight

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/transform"
)

// TestPendingSeverityValidate (phase 23a, user 2026-11-13): validate's waiting messages are
// pending like the post's. The inventory item and the reservation block are asserted in
// TestOnlineItems and TestOnlineBlocks; this covers the relationship and the restriction.
func TestPendingSeverityValidate(t *testing.T) {
	check := func(t *testing.T, is []Issue, problem string) {
		t.Helper()
		n := 0
		for _, i := range is {
			if strings.Contains(i.Problem, problem) {
				n++
				if i.Severity != transform.SeverityPending {
					t.Errorf("%q: severity %s", i.Problem, i.Severity)
				}
			}
		}
		if n == 0 {
			t.Errorf("no problem %q in %+v", problem, is)
		}
	}

	t.Run("relationship waits for the other profile", func(t *testing.T) {
		opt := testOptions(t)
		dir := t.TempDir()
		files, _ := filepath.Glob(filepath.Join(testdataDir, "catalogue", "*.json"))
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, filepath.Base(f)), string(data))
		}
		writeFile(t, filepath.Join(dir, catalogue.ListRelationshipPairs+".json"), `{"items": [
		  {"code": "COMPANY|C-MASTER|COMPANY|C-SUB", "description": "Company Master|Company Subsidiary"}
		], "list": "relationshipPairs", "source": "cloud"}`)
		cat, err := catalogue.Read(dir)
		if err != nil {
			t.Fatal(err)
		}
		opt.Profile.Resolver.Catalogue = cat
		p := filepath.Join(t.TempDir(), "master.xml")
		writeFile(t, p, `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="CORPORATE">`+
			`<IndividualName><nameSur>Example Holding</nameSur></IndividualName>`+
			`<Relationships><Relationship xmlns="relationship.fidelio.3.0" destinationSystem="ORS"><Relations><Relation relation="C-MASTER">`+
			`<relatedToObjectType>CORPORATE</relatedToObjectType><relatedToObjectSourceId>14698</relatedToObjectSourceId>`+
			`<relatedToObjectDestId>99351963</relatedToObjectDestId><primaryRelation>1</primaryRelation></Relation></Relations></Relationship></Relationships>`+
			`<mfResort>AJM</mfResort><mfResortProfileID>24478</mfResortProfileID></Profile>`)
		check(t, Offline([]string{p}, opt), "profile 14698 is not in this export; the relationship waits")
	})

	t.Run("restriction waits for its block", func(t *testing.T) {
		files, err := filepath.Glob(filepath.Join("..", "transform", "testdata", "ravr_closed", "*.xml"))
		if err != nil || len(files) == 0 {
			t.Fatal("no restriction samples", err)
		}
		cloud := &fakeCloud{businessDate: "2027-01-01", blocks: map[string]bool{}}
		opt := testOptions(t)
		opt.Restriction = transform.RestrictionOptions{Resolver: opt.Reservation.Resolver, HotelID: "EH", BusinessDate: "2027-01-01"}
		is, err := Online(context.Background(), files, opt, nil, cloud)
		if err != nil {
			t.Fatal(err)
		}
		check(t, is, "block not found in the cloud nor in this export: the restriction waits for it")
	})
}
