package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/transform"
)

// reopenFile writes a RAVR file that opens (OPEN) a rate or a block on nights nights from start.
func reopenFile(t *testing.T, dir, rate, block, start string, nights string) string {
	t.Helper()
	scope := ""
	if rate != "" {
		scope = "<rateCode>" + rate + "</rateCode>"
	}
	if block != "" {
		scope = "<rateCode>****allot_restr****</rateCode><blockCode>" + block + "</blockCode>"
	}
	f := filepath.Join(dir, "eh.ravr.910.xml")
	body := `<?xml version = '1.0' encoding = 'UTF-8'?><?Label EH|RAVR|910|SUCCESS?><Ravr xmlns="ravr.fidelio.2.0" rateCriteria="RATECODE" roomCriteria="ROOMCLASS">` +
		`<HotelReference><hotelCode>EH</hotelCode></HotelReference>` + scope + `<TimeSpan timeUnitType="DAY"><startTime>` + start + `T00:00:00.000</startTime><numberOfTimeUnits>` + nights +
		`</numberOfTimeUnits></TimeSpan><days>0</days><currentRestrictionCode>OPEN</currentRestrictionCode></Ravr>`
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func reopened(issues []Issue) []string {
	var out []string
	for _, i := range issues {
		if i.Severity == transform.SeverityWarning && strings.Contains(i.Problem, "reopened in V5") {
			out = append(out, i.Problem)
		}
	}
	return out
}

// TestPostRestrictionReopened (phase 62f, R-11): a closing posted earlier that V5 has opened
// again is named while OPERA Cloud still holds it; nothing is sent. Once it is removed in OPERA
// Cloud, or when nothing was ever posted for it, there is no warning.
func TestPostRestrictionReopened(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	cloud := &fakeCloud{blocks: map[string]string{"9001": "GRP1"}}
	files := ravrFiles(t, ravrClosed)
	opt := restrictionPostOptions(t, st, cloud)
	res, err := Post(ctx, files, opt)
	if err != nil || len(reopened(res.Problems)) != 0 {
		t.Fatalf("first post: %v %v", err, reopened(res.Problems))
	}
	posts := cloud.restr.posts

	run := func(f ...string) []string {
		t.Helper()
		res, err := Post(ctx, f, opt)
		if err != nil || len(errorsOf(res.Problems)) > 0 || cloud.restr.posts != posts {
			t.Fatalf("%v %v, %d posts", err, errorsOf(res.Problems), cloud.restr.posts)
		}
		return reopened(res.Problems)
	}
	rate := reopenFile(t, t.TempDir(), "AAC", "", "2027-03-01", "3")
	got := run(rate)
	if len(got) != 2 || !strings.Contains(got[0], "rate AAC") || !strings.Contains(got[0], "Closed on 2027-03-01") || !strings.Contains(got[1], "2027-03-03") {
		t.Errorf("rate reopened: %q", got)
	}
	// The same opening in one export with the closing: nothing is sent for it, the cloud keeps it.
	if got := run(append(append([]string{}, files...), rate)...); len(got) != 2 {
		t.Errorf("with the closing in the export: %q", got)
	}
	if got := run(reopenFile(t, t.TempDir(), "", "GRP1", "2027-03-10", "1")); len(got) != 1 || !strings.Contains(got[0], "block GRP1") || !strings.Contains(got[0], "2027-03-10") || strings.Contains(got[0], "2027-03-11") {
		t.Errorf("block reopened: %q", got)
	}
	gets := cloud.restr.gets
	if got := run(reopenFile(t, t.TempDir(), "", "", "2027-05-01", "2")); len(got) != 0 || cloud.restr.gets != gets {
		t.Errorf("never closed: %q, %d reads", got, cloud.restr.gets-gets)
	}
	cloud.restr.hotel = nil // removed in OPERA Cloud
	if got := run(rate); len(got) != 0 {
		t.Errorf("removed in the cloud: %q", got)
	}
}
