package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// TestReportOpenCSV: report --open lists the jobs that are not done with the folder their file
// is in now, writes open-steps.csv into a run folder of its own, and leaves the store as it is.
func TestReportOpenCSV(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "store.db")
	export := filepath.Join(dir, "export")
	os.MkdirAll(filepath.Join(export, "Pending"), 0o755)
	moved := filepath.Join(export, "r2.xml") // posted from the top, moved to Pending by the app
	os.WriteFile(filepath.Join(export, "Pending", "r2.xml"), []byte("<x/>"), 0o644)
	top := filepath.Join(export, "r3.xml")
	os.WriteFile(top, []byte("<x/>"), 0o644)

	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	done, _ := st.Enqueue(ctx, store.EntityReservation, "2", store.StepCreate, moved, "h")
	done, _ = st.Begin(ctx, done)
	st.Done(ctx, done, "9002")
	link, _ := st.Enqueue(ctx, store.EntityReservation, "2", store.StepBlockLink, moved, "GRP1|h")
	st.Wait(ctx, link, []string{"block:GRP1"})
	failed, _ := st.Enqueue(ctx, store.EntityReservation, "3", store.StepCreate, top, "h")
	failed, _ = st.Begin(ctx, failed)
	st.Fail(ctx, failed, "postReservation: HTTP 400 (Invalid special requests; RSV01299)")
	st.Enqueue(ctx, store.EntityProfile, "4", store.StepKeywords, filepath.Join(export, "gone.xml"), "h")
	st.Close()
	before, _ := os.ReadFile(path)

	var out, errOut bytes.Buffer
	if code := run(ctx, []string{"--store", path, "report", "--open"}, &out, &errOut); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var s openSummary
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Open != 3 || len(s.Rows) != 3 || s.Counts["Block link"]["Waiting"] != 1 || s.Counts["Create"]["Failed"] != 1 ||
		s.Counts["Keywords"]["Not started"] != 1 {
		t.Errorf("summary %s", out.String())
	}
	if filepath.Base(s.CSV) != "open-steps.csv" || !strings.HasPrefix(filepath.Base(filepath.Dir(s.CSV)), "open-") ||
		filepath.Dir(filepath.Dir(s.CSV)) != dir {
		t.Errorf("csv path %s", s.CSV)
	}
	csv, err := os.ReadFile(s.CSV)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"kind,record,v5Id,cloudId,status,waitingOn,reason,file,folder,lastTried,attempt",
		"Block link,Reservation,2,9002,Waiting,block:GRP1,,r2.xml,Pending,",
		"Create,Reservation,3,,Failed,,postReservation: HTTP 400 (Invalid special requests; RSV01299),r3.xml,(not sorted),",
		"Keywords,Profile,4,,Not started,,,gone.xml,(not found),",
	} {
		if !strings.Contains(string(csv), want) {
			t.Errorf("open-steps.csv lacks %q:\n%s", want, csv)
		}
	}
	if strings.Contains(string(csv), "Create,Reservation,2") {
		t.Errorf("a done job is listed:\n%s", csv)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("report --open changed the job store")
	}

	for _, args := range [][]string{{"report", "--open", "--all"}, {"report", "--open", "--run", "x"}} {
		errOut.Reset()
		code := run(ctx, append([]string{"--store", path}, args...), &out, &errOut)
		if code != exitProblems || !strings.Contains(errOut.String(), "--open excludes --run and --all") {
			t.Errorf("%v: exit %d: %s", args, code, errOut.String())
		}
	}
}
