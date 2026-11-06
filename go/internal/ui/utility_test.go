package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestUtilityPostGate: the post of a CSV file is refused until a check of that file found no
// error; a check with errors or a changed file closes it again. The commands get the kind and
// the absolute file path.
func TestUtilityPostGate(t *testing.T) {
	a, f, root := testApp(t)
	csv := filepath.Join(root, "in", "Room_Status.csv")
	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644)

	if _, err := a.UtilityPost("room-status", "in/Room_Status.csv", nil); err == nil || !strings.Contains(err.Error(), "check the file first") {
		t.Errorf("post before check: %v", err)
	}
	f.checkErr = true
	if r, err := a.UtilityCheck("room-status", "in/Room_Status.csv"); err != nil || r.ExitCode != 1 || a.UtilityPostReady("room-status", "in/Room_Status.csv") {
		t.Errorf("check with errors: %+v %v", r, err)
	}
	f.checkErr = false
	if _, err := a.UtilityCheck("room-status", "in/Room_Status.csv"); err != nil || !a.UtilityPostReady("room-status", "in/Room_Status.csv") {
		t.Errorf("clean check: %v", err)
	}
	if _, err := a.UtilityPost("room-status", "in/Room_Status.csv", nil); err != nil {
		t.Errorf("post: %v", err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Contains(last, "utility") || !slices.Contains(last, "room-status") || !slices.Contains(last, csv) || slices.Contains(last, "--dry-run") {
		t.Errorf("post args %v", last)
	}

	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,CL\n"), 0o644)
	if a.UtilityPostReady("room-status", "in/Room_Status.csv") {
		t.Error("changed file still ready")
	}
	if _, err := a.UtilityDryRun("room-status", "in/Room_Status.csv"); err != nil || !slices.Contains(f.calls[len(f.calls)-1], "--dry-run") {
		t.Errorf("dry run: %v %v", err, f.calls[len(f.calls)-1])
	}
}

// TestUtilityRemembered: the menu tab and each utility's CSV file come back on the next start.
func TestUtilityRemembered(t *testing.T) {
	a, _, root := testApp(t)
	if a.Group() != "oxi2ohip" {
		t.Errorf("default tab %q", a.Group())
	}
	if err := a.SetGroup("utilities"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetGroup("other"); err == nil {
		t.Error("unknown tab accepted")
	}
	if err := a.SetUtilityFile("room-status", "in/Room_Status.csv"); err != nil {
		t.Fatal(err)
	}
	b := New(root)
	if b.Group() != "utilities" || b.UtilityFile("room-status") != "in/Room_Status.csv" {
		t.Errorf("not remembered: %q %q", b.Group(), b.UtilityFile("room-status"))
	}
}

// TestPostingSettings: the cashier and the payment method are written into the settings file
// with every other key kept; empty values remove their keys; a missing file is created.
func TestPostingSettings(t *testing.T) {
	a, _, root := testApp(t)
	if p, err := a.PostingSettings(); err != nil || p != (PostingSettings{}) {
		t.Fatalf("defaults %+v %v", p, err)
	}
	p, err := a.SetPostingSettings(PostingSettings{CashierID: 24, PaymentMethod: " ca ", TransactionCode: " 9451 ", DueOutRate: " cutoff "})
	if err != nil || p != (PostingSettings{CashierID: 24, PaymentMethod: "CA", TransactionCode: "9451", DueOutRate: "CUTOFF"}) {
		t.Fatalf("saved %+v %v", p, err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "settings.json"))
	for _, want := range []string{`"workers": 2`, `"cancellationSync": true`, `"cashierId": 24`, `"migrationPaymentMethod": "CA"`, `"migrationTransactionCode": "9451"`, `"dueOutRatePlanCode": "CUTOFF"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("settings lack %s:\n%s", want, raw)
		}
	}
	if p, err := a.SetPostingSettings(PostingSettings{}); err != nil || p != (PostingSettings{}) || strings.Contains(readFile(t, root), "cashierId") || strings.Contains(readFile(t, root), "dueOutRatePlanCode") {
		t.Errorf("cleared %+v %v", p, err)
	}
	if _, err := a.SetPostingSettings(PostingSettings{CashierID: -1}); err == nil {
		t.Error("negative cashier accepted")
	}
	os.Remove(filepath.Join(root, "settings.json"))
	if _, err := a.SetPostingSettings(PostingSettings{CashierID: 7}); err != nil || !strings.Contains(readFile(t, root), `"cashierId": 7`) {
		t.Errorf("new file: %v", err)
	}
}

func readFile(t *testing.T, root string) string {
	b, _ := os.ReadFile(filepath.Join(root, "settings.json"))
	return string(b)
}

// TestUtilityCompare: the compare gets the kind and both absolute paths, needs a report, and the
// report of each ledger comes back on the next start.
func TestUtilityCompare(t *testing.T) {
	a, f, root := testApp(t)
	if _, err := a.UtilityCompare("ar-ledger", "in/AR_Ledger.csv", ""); err == nil {
		t.Error("compare without a report")
	}
	if _, err := a.UtilityCompare("ar-ledger", "in/AR_Ledger.csv", "in/AR Aging.pdf"); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Contains(last, "compare") || !slices.Contains(last, filepath.Join(root, "in", "AR_Ledger.csv")) || !slices.Contains(last, filepath.Join(root, "in", "AR Aging.pdf")) {
		t.Errorf("compare args %v", last)
	}
	if err := a.SetUtilityReport("ar-ledger", "in/AR Aging.pdf"); err != nil {
		t.Fatal(err)
	}
	if b := New(root); b.UtilityReport("ar-ledger") != "in/AR Aging.pdf" || b.UtilityReport("deposit-ledger") != "" {
		t.Errorf("report not remembered: %q", b.UtilityReport("ar-ledger"))
	}
	var kind string
	a.PickOpenFile = func(_, _, k string) (string, error) { kind = k; return "x.pdf", nil }
	if p, err := a.OpenPDF("V5 report", "", "in/AR_Ledger.csv"); err != nil || p != "x.pdf" || kind != "pdf" {
		t.Errorf("open pdf %q %v %q", p, err, kind)
	}
}

// TestLedgerPostGate: a ledger's post opens after a check with error lines when a line is Ready
// (and stays shut without one); one line goes with --lines; room status still needs a clean
// check, and cannot post chosen lines.
func TestLedgerPostGate(t *testing.T) {
	a, f, root := testApp(t)
	csv := filepath.Join(root, "in", "Guest_Ledger.csv")
	os.WriteFile(csv, []byte("CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM\n1,SGD,5,1,0101\n2,SGD,6,1,0102\n"), 0o644)

	f.checkOut = `[{"key":"1/1","line":2,"status":"Error"},{"key":"2/1","line":3,"status":"Waiting"}]`
	if r, _ := a.UtilityCheck("guest-ledger", "in/Guest_Ledger.csv"); r.ExitCode != 1 || a.UtilityPostReady("guest-ledger", "in/Guest_Ledger.csv") {
		t.Errorf("no Ready line, yet the post is open")
	}
	f.checkOut = `[{"key":"1/1","line":2,"status":"Error"},{"key":"2/1","line":3,"status":"Ready"}]`
	if r, _ := a.UtilityCheck("guest-ledger", "in/Guest_Ledger.csv"); r.ExitCode != 1 || !a.UtilityPostReady("guest-ledger", "in/Guest_Ledger.csv") {
		t.Fatalf("a Ready line beside an error: the post stays shut")
	}
	if _, err := a.UtilityPost("guest-ledger", "in/Guest_Ledger.csv", []int{3}); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if i := slices.Index(last, "--lines"); i < 0 || last[i+1] != "3" {
		t.Errorf("one line: %v", last)
	}
	if _, err := a.UtilityPost("guest-ledger", "in/Guest_Ledger.csv", nil); err != nil || slices.Contains(f.calls[len(f.calls)-1], "--lines") {
		t.Errorf("all ready: %v %v", err, f.calls[len(f.calls)-1])
	}
	os.WriteFile(csv, []byte("CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM\n1,SGD,7,1,0101\n"), 0o644)
	if a.UtilityPostReady("guest-ledger", "in/Guest_Ledger.csv") {
		t.Error("changed file still open")
	}

	rs := filepath.Join(root, "in", "Room_Status.csv")
	os.WriteFile(rs, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644)
	f.checkOut = `[{"key":"0101","line":2,"status":"Error"},{"key":"0102","line":3,"status":"Ready"}]`
	if a.UtilityCheck("room-status", "in/Room_Status.csv"); a.UtilityPostReady("room-status", "in/Room_Status.csv") {
		t.Error("room status opened with an error line")
	}
	f.checkOut = `[{"key":"0102","line":3,"status":"Ready"}]`
	a.UtilityCheck("room-status", "in/Room_Status.csv")
	if _, err := a.UtilityPost("room-status", "in/Room_Status.csv", []int{3}); err == nil {
		t.Error("room status posted chosen lines")
	}
}
