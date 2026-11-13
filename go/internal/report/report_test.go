package report

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/store"
)

// TestClass: error texts seen on UAT fall into stable classes.
func TestClass(t *testing.T) {
	tests := []struct{ in, want string }{
		{"postCheckIn: HTTP 400 (Failed to authorize amount on credit card upon check-in; FOF00073)", "postCheckIn HTTP 400 FOF00073"},
		{"putRoutingInstructions: HTTP 400 (Overlapping instructions were found; OPERAWS-FOF00031)", "putRoutingInstructions HTTP 400 OPERAWS-FOF00031"},
		{"postReservation: HTTP 400 (There are no more rooms available for room type DXTB on 2025-11-22 for Block EAS211125X; There are …)",
			"postReservation HTTP 400 There are no more rooms available for room type DXTB on #-#-# for Block EAS#X"},
		{"postReservation: HTTP 500 (internal error)", "postReservation HTTP 500 internal error"},
		{"create outcome unknown (postProfile: context deadline exceeded); verified on the next run", "other timeout"},
		{"room grid: getBlockAvailability: Get \"https://x\": context deadline exceeded; checked on the next run", "room grid timeout"},
		{"cloud reservation 905155 holds room 0815, V5 room 1209: not checked in", "cloud reservation # holds room #, V# room #: not checked in"},
	}
	for _, tc := range tests {
		if got := Class(tc.in); got != tc.want {
			t.Errorf("Class(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

// TestBuild: counts per entity, step and status; only failed and inflight errors are classed,
// most frequent first, with a few examples.
func TestBuild(t *testing.T) {
	jobs := []store.Job{
		{Entity: "reservation", SrcID: "1", Step: "create", Status: store.Done, DstID: "9"},
		{Entity: "reservation", SrcID: "2", Step: "create", Status: store.Failed, LastError: "postReservation: HTTP 400 (x; RSV01299)"},
		{Entity: "reservation", SrcID: "3", Step: "create", Status: store.Failed, LastError: "postReservation: HTTP 400 (y; RSV01299)"},
		{Entity: "reservation", SrcID: "3", Step: "checkIn", Status: store.Inflight, LastError: "postCheckIn: context deadline exceeded"},
		{Entity: "profile", SrcID: "7", Step: "create", Status: store.Waiting, LastError: "ignored: not failed"},
	}
	counts, classes := Build(jobs)
	if counts["reservation"]["create"]["done"] != 1 || counts["reservation"]["create"]["failed"] != 2 ||
		counts["reservation"]["checkIn"]["inflight"] != 1 || counts["profile"]["create"]["waiting"] != 1 {
		t.Errorf("counts %v", counts)
	}
	if len(classes) != 2 || classes[0].Class != "postReservation HTTP 400 RSV01299" || classes[0].Count != 2 ||
		strings.Join(classes[0].Examples, ",") != "reservation 2 create,reservation 3 create" || classes[1].Class != "postCheckIn timeout" {
		t.Errorf("classes %+v", classes)
	}
}

// TestWriteCSV: one row per job with its class; a card-like number in an error keeps only its
// last 4 digits.
func TestWriteCSV(t *testing.T) {
	var buf bytes.Buffer
	at := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	err := WriteCSV(&buf, []store.Job{
		{Entity: "reservation", SrcID: "2", Step: "create", Status: store.Failed, Attempt: 1, File: "a.xml", UpdatedAt: at,
			LastError: "postReservation: HTTP 400 (card 4111 1111 1111 1111 refused; RSV01299)"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || strings.Join(rows[0], ",") != strings.Join(CSVHeader, ",") {
		t.Fatalf("rows %v", rows)
	}
	r := rows[1]
	if r[6] != "postReservation HTTP 400 RSV01299" || strings.Contains(r[7], "4111 1111") || !strings.Contains(r[7], "XXXXXXXXXXXX1111") || r[10] != "2026-10-22T12:00:00Z" ||
		r[11] != "error" {
		t.Errorf("row %v", r)
	}
}

// TestJobSeverity (phase 23a): report.csv's severity column from the job status.
func TestJobSeverity(t *testing.T) {
	for s, want := range map[store.Status]string{store.Waiting: "pending", store.Pending: "pending",
		store.Failed: "error", store.Inflight: "error", store.Done: ""} {
		if got := JobSeverity(s); got != want {
			t.Errorf("%s: %q, want %q", s, got, want)
		}
	}
}
