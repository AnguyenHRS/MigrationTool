package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/cli"
)

// TestSentBodies (phase 33c): the app asks `audit --all --id` for a record and returns its
// rows with the bodies read from the export; a body over the shown limit is cut and flagged;
// a "body not kept" row has no body.
func TestSentBodies(t *testing.T) {
	a, _, root := testApp(t)
	dir := filepath.Join(root, "runs", "audit-x")
	big := `{"x":"` + strings.Repeat("a", maxShownBody) + `"}`
	var got []string
	a.run = func(_ context.Context, args []string, stdout, _ io.Writer) int {
		got = args
		os.MkdirAll(filepath.Join(dir, "bodies"), 0o755)
		os.WriteFile(filepath.Join(dir, "bodies", "000000001-profile-49463-postProfile.json"), []byte(`{"a": 1}`), 0o644)
		os.WriteFile(filepath.Join(dir, "bodies", "000000002-profile-49463_h-putProfile.json"), []byte(big), 0o644)
		csv := strings.Join(cli.AuditCSVHeader, ",") + "\n" +
			"profile,49463,create,postProfile,POST,/crm/v1/profiles,501,201,t1,r1,h,000000001-profile-49463-postProfile.json\n" +
			"profile,49463|h,missingData,putProfile,PUT,/crm/v1/profiles/501,501,200,t2,r2,h,000000002-profile-49463_h-putProfile.json\n" +
			"profile,49463,create,,POST,/crm/v1/profiles,,201,t0,r0,," + cli.NotKept + "\n" +
			"profile,49463,update,,PUT,/crm/v1/profiles/501,,0,t3,r3,," + cli.AnswerLost + "\n"
		os.WriteFile(filepath.Join(dir, "audit.csv"), []byte(csv), 0o644)
		fmt.Fprintf(stdout, `{"csv":%q,"dir":%q,"incompleteRuns":["r2"]}`, filepath.Join(dir, "audit.csv"), dir)
		return 0
	}
	r, err := a.SentBodies("profile", "49463")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(got, "audit")
	if i < 0 || strings.Join(got[i:], " ") != "audit --all --id 49463 --entity profile" {
		t.Errorf("args %v", got)
	}
	if len(r.Rows) != 4 || r.Dir != dir || len(r.IncompleteRuns) != 1 {
		t.Fatalf("result %+v", r)
	}
	if r.Rows[0].Body != `{"a": 1}` || !r.Rows[0].Kept || r.Rows[0].Truncated || r.Rows[0].Operation != "postProfile" {
		t.Errorf("row 0 %+v", r.Rows[0])
	}
	if !r.Rows[1].Truncated || len(r.Rows[1].Body) != maxShownBody || r.Rows[1].Record != "49463|h" {
		t.Errorf("row 1 truncated %v, %d bytes", r.Rows[1].Truncated, len(r.Rows[1].Body))
	}
	if r.Rows[2].Kept || r.Rows[2].Body != "" || r.Rows[2].BodyFile != cli.NotKept {
		t.Errorf("row 2 %+v", r.Rows[2])
	}
	if r.Rows[3].Kept || r.Rows[3].Body != "" || r.Rows[3].BodyFile != cli.AnswerLost {
		t.Errorf("row 3 %+v", r.Rows[3])
	}
	if _, err := a.SentBodies("", ""); err == nil {
		t.Error("an empty ID was accepted")
	}
}

// TestExportSentBodies (phase 33c): the run's export is `audit --run <run>`, the latest when "".
func TestExportSentBodies(t *testing.T) {
	a, f, _ := testApp(t)
	for run, want := range map[string]string{"r1": "audit --run r1", "": "audit"} {
		if _, err := a.ExportSentBodies(run); err != nil {
			t.Fatal(err)
		}
		args := f.calls[len(f.calls)-1]
		i := slices.Index(args, "audit")
		if i < 0 || strings.Join(args[i:], " ") != want {
			t.Errorf("run %q: args %v", run, args)
		}
	}
}
