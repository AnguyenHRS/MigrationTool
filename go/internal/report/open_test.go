package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/store"
)

// TestOpenSteps: every job that is not done is listed once with its kind, record and status,
// in the list's order; a done job is not; the cloud ID comes from the record's create.
func TestOpenSteps(t *testing.T) {
	at := time.Date(2026, 11, 13, 9, 30, 0, 0, time.UTC)
	res, prof, blk := store.EntityReservation, store.EntityProfile, store.EntityBlock
	kinds := []struct {
		entity, step, kind, record string
	}{
		{res, store.StepBlockLink, "Block link", "Reservation"},
		{res, store.StepCombineShare, "Share join", "Reservation"},
		{res, store.StepRoomRouting, "Room routing", "Reservation"},
		{res, store.StepCheckIn, "Check-in", "Reservation"},
		{res, store.StepCancel, "Cancel", "Reservation"},
		{res, store.StepReinstate, "Reinstate", "Reservation"},
		{res, store.StepRouting, "Routing", "Reservation"},
		{res, store.StepFixedCharges, "Fixed charges", "Reservation"},
		{prof, store.StepARAccount, "AR account", "Profile"},
		{prof, store.StepKeywords, "Keywords", "Profile"},
		{prof, store.StepPreferences, "Preferences", "Profile"},
		{prof, store.StepNegotiatedRates, "Negotiated rates", "Profile"},
		{prof, store.StepCommissionAccount, "Commission", "Profile"},
		{prof, store.StepRelationships, "Relationship", "Profile"},
		{blk, store.StepBlockGrid, "Block grid", "Block"},
		{blk, store.StepBlockStatus, "Block status", "Block"},
		{res, store.StepUpdate, "Update", "Reservation"},
		{store.EntityRate, store.StepCreate, "Create", "Rate"},
		{store.EntityRate, store.StepRateSchedules, "Rate schedules", "Rate"},
		{store.EntityDeposit, store.StepDeposit, "Deposit", "Deposit"},
		{store.EntityARLedger, store.StepPosting, "Ledger posting", "AR ledger"},
		{store.EntityStampRemoval, store.StepRemove, "Remove keyword", "Profile"},
		{store.EntityRoomStatus, "Clean", "Room status", "Room"},
		{store.EntityOutOfOrder, "OO", "Out of order", "Room"},
		{"later", "newStep", "newStep", "later"},
	}
	statuses := []struct {
		status store.Status
		want   string
	}{{store.Waiting, "Waiting"}, {store.Failed, "Failed"}, {store.Inflight, "Unfinished"}, {store.Pending, "Not started"}}

	// Stored in reverse, so the order is the report's and not the input's.
	var jobs []store.Job
	for i := len(kinds) - 1; i >= 0; i-- {
		k := kinds[i]
		st := statuses[i%len(statuses)].status
		jobs = append(jobs, store.Job{Entity: k.entity, SrcID: "100", Step: k.step, Status: st, UpdatedAt: at})
	}
	jobs = append(jobs,
		store.Job{Entity: res, SrcID: "100", Step: store.StepCreate, Status: store.Done, DstID: "9001"},
		store.Job{Entity: res, SrcID: "200", Step: store.StepBlockLink, Status: store.Waiting, WaitingOn: "block:GRP1",
			File: "runs\\batch\\r200.xml", UpdatedAt: at},
		store.Job{Entity: res, SrcID: "200", Step: store.StepRouting, Status: store.Failed, Attempt: 2,
			LastError: "putRoutingInstructions: HTTP 400 (card 4111111111111111)", DstID: "9002"},
	)
	steps := OpenSteps(jobs, func(path string) string { return "Pending" })

	if len(steps) != len(kinds)+2 {
		t.Fatalf("%d rows, want %d", len(steps), len(kinds)+2)
	}
	var got []string
	seen := map[string]bool{}
	for _, s := range steps {
		if !seen[s.Kind] {
			seen[s.Kind] = true
			got = append(got, s.Kind)
		}
		if s.Kind == "Create" && s.Record == "Reservation" {
			t.Errorf("done job listed: %+v", s)
		}
	}
	var want []string
	for _, k := range kinds {
		want = append(want, k.kind)
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("kinds in order\n got %v\nwant %v", got, want)
	}
	find := func(kind, v5 string) OpenStep {
		for _, s := range steps {
			if s.Kind == kind && s.V5ID == v5 {
				return s
			}
		}
		t.Fatalf("no row %s %s", kind, v5)
		return OpenStep{}
	}
	for i, k := range kinds {
		s := find(k.kind, "100")
		if s.Record != k.record || s.Status != statuses[i%len(statuses)].want || s.LastTried != "2026-11-13T09:30:00Z" {
			t.Errorf("%s: %+v", k.kind, s)
		}
	}
	// The cloud ID of a step without one is the create's; a step of another record gets none.
	if s := find("Block link", "100"); s.CloudID != "9001" || s.Folder != "" || s.File != "" {
		t.Errorf("block link 100: %+v", s)
	}
	if s := find("Block link", "200"); s.CloudID != "" || s.WaitingOn != "block:GRP1" || s.File != "r200.xml" || s.Folder != "Pending" {
		t.Errorf("block link 200: %+v", s)
	}
	if s := find("Routing", "200"); s.CloudID != "9002" || s.Attempt != 2 || strings.Contains(s.Reason, "4111111111111111") ||
		!strings.Contains(s.Reason, "1111") {
		t.Errorf("routing 200: %+v", s)
	}

	counts := OpenCounts(steps)
	// Totals per kind: the status of each kind's row turns with its place in the table.
	total := func(kind string) int {
		n := 0
		for _, c := range counts[kind] {
			n += c
		}
		return n
	}
	if counts["Block link"]["Waiting"] != 2 || total("Routing") != 2 || counts["Routing"]["Failed"] < 1 || total("Create") != 1 {
		t.Errorf("counts %v", counts)
	}

	var buf bytes.Buffer
	if err := WriteOpenCSV(&buf, steps); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != len(steps)+1 || lines[0] != strings.Join(OpenCSVHeader, ",") ||
		!strings.Contains(buf.String(), "Block link,Reservation,200,,Waiting,block:GRP1,,r200.xml,Pending,2026-11-13T09:30:00Z,0") {
		t.Errorf("csv\n%s", buf.String())
	}
	if empty := OpenSteps(nil, nil); empty == nil || len(empty) != 0 {
		t.Error("no jobs must give an empty list, not nil")
	}
}

func TestNextStep(t *testing.T) {
	cases := []struct {
		in   OpenStep
		want string
	}{
		{OpenStep{Status: "Waiting", WaitingOn: "reservation:123"}, "Post reservation 123 first"},
		{OpenStep{Status: "Waiting", WaitingOn: "block:GRP1"}, "Post block GRP1 first"},
		{OpenStep{Status: "Waiting", WaitingOn: "rate:BAR"}, "Post rate BAR first"},
		{OpenStep{Status: "Waiting", WaitingOn: "businessDate:2026-11-20"}, "Post again when the business date is 2026-11-20"},
		{OpenStep{Status: "Waiting", WaitingOn: "update"}, "Post with Update changed records on"},
		{OpenStep{Status: "Waiting", WaitingOn: "other:x"}, "Waits on other:x: post again when it is done"},
		{OpenStep{Status: "Waiting"}, "Post again"},
		{OpenStep{Status: "Failed", Reason: "room 0121 is not mapped\nmore"}, "Fix: room 0121 is not mapped; then post again"},
		{OpenStep{Status: "Failed"}, "Fix the cause, then post again"},
		{OpenStep{Status: "Not started"}, "Post again"},
		{OpenStep{Status: "Unfinished"}, "Post again"},
	}
	for _, tc := range cases {
		if got := NextStep(tc.in); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.in, got, tc.want)
		}
	}
	long := NextStep(OpenStep{Status: "Failed", Reason: strings.Repeat("x", 300)})
	if len([]rune(long)) > len("Fix: ; then post again")+160 {
		t.Errorf("long reason not shortened: %d", len(long))
	}
}
