package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// dryRunPending runs `post --dry-run` on sample reservation 30081651, with the block code of a
// block that is in neither the export nor the cloud when withBlock is set: the reservation is
// planned without it and its link waits (severity pending, phase 23a).
func dryRunPending(t *testing.T, withBlock bool) (code int, out string, warnings, errs int) {
	t.Helper()
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	res := string(mustReadFile(t, "../../../testdata/samples/reservation/30081651.xml"))
	if withBlock {
		res = strings.Replace(res, "</RoomStay>", "<inventoryBlockCode>TST130626X</inventoryBlockCode></RoomStay>", 1)
	}
	os.WriteFile(filepath.Join(in, "30081651.xml"), []byte(res), 0o644)
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "workers": 2}`), 0o644)
	args := []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", "--dry-run", in,
	}
	var stdout, stderr bytes.Buffer
	code = run(context.Background(), args, &stdout, &stderr)
	var s struct {
		Out      string
		Problems struct{ Errors, Warnings int }
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("summary: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	return code, s.Out, s.Problems.Warnings, s.Problems.Errors
}

// TestPendingKeepsExitCode: a run whose only new problem is pending exits as it would without
// it, and the pending problem counts where the warning counted.
func TestPendingKeepsExitCode(t *testing.T) {
	plainCode, _, plainWarn, plainErr := dryRunPending(t, false)
	code, _, warn, errs := dryRunPending(t, true)
	if code != plainCode || errs != plainErr {
		t.Errorf("exit %d errors %d, without the block exit %d errors %d", code, errs, plainCode, plainErr)
	}
	if warn != plainWarn+1 {
		t.Errorf("warnings %d, want %d (the pending block link counted)", warn, plainWarn+1)
	}
}

// TestPendingInProblemsJSON: problems.json carries the severity "pending", and report.csv
// gives each open job its severity (a waiting job pending, a failed one an error).
func TestPendingInProblemsJSON(t *testing.T) {
	_, out, _, _ := dryRunPending(t, true)
	var issues []struct{ Problem, Severity string }
	if err := json.Unmarshal(mustReadFile(t, filepath.Join(out, "problems.json")), &issues); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, i := range issues {
		if strings.Contains(i.Problem, "block TST130626X is not in the cloud nor in this export") {
			n++
			if i.Severity != "pending" {
				t.Errorf("severity %q", i.Severity)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d block link problems in %+v", n, issues)
	}

	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "store.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartRun(ctx, "20261113-120000", "post"); err != nil {
		t.Fatal(err)
	}
	link, _ := st.Enqueue(ctx, store.EntityReservation, "2", store.StepBlockLink, "b.xml", "GRP1|h")
	st.Wait(ctx, link, []string{"block:GRP1"})
	failed, _ := st.Enqueue(ctx, store.EntityReservation, "3", store.StepCreate, "c.xml", "h")
	failed, _ = st.Begin(ctx, failed)
	st.Fail(ctx, failed, "postReservation: HTTP 400 (Invalid special requests; RSV01299)")
	st.FinishRun(ctx, "20261113-120000", `{"run":"20261113-120000"}`)
	st.Close()
	var out2, errOut bytes.Buffer
	if code := run(ctx, []string{"--store", path, "report"}, &out2, &errOut); code != exitOK {
		t.Fatalf("report exit %d: %s", code, errOut.String())
	}
	rows, err := csv.NewReader(bytes.NewReader(mustReadFile(t, filepath.Join(dir, "20261113-120000", "report.csv")))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	// The severity column by its name: later phases add columns after it (23c: mark).
	col := slices.Index(rows[0], "severity")
	sev := map[string]string{}
	for _, r := range rows[1:] {
		if col >= 0 {
			sev[r[2]] = r[col]
		}
	}
	if col < 0 || sev[store.StepBlockLink] != "pending" || sev[store.StepCreate] != "error" {
		t.Errorf("report.csv %v", rows)
	}
}
