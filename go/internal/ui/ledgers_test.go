package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

// ledgerHotel is an app on a hotel folder with an empty job store.
type ledgerHotel struct {
	t    *testing.T
	a    *App
	root string
	dir  string // the hotel folder
}

func newLedgerHotel(t *testing.T) *ledgerHotel {
	t.Helper()
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	f.tracking, f.avail = verifyFixtures(time.Now().Add(-time.Hour), false)
	h := &ledgerHotel{t: t, a: a, root: root, dir: filepath.Join(root, hotelsDir, "HRSSG-UAT")}
	os.Remove(h.storePath()) // the legacy fixture's placeholder bytes
	st, err := store.Open(h.storePath())
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	return h
}

func (h *ledgerHotel) storePath() string { return filepath.Join(h.dir, "store", "store.db") }

// file writes a V5 file and returns its path.
func (h *ledgerHotel) file(name, body string) string {
	h.t.Helper()
	p := filepath.Join(h.root, "in", name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		h.t.Fatal(err)
	}
	return p
}

// post records a posted ledger line.
func (h *ledgerHotel) post(entity, step, key string) {
	h.t.Helper()
	ctx := context.Background()
	st, err := store.Open(h.storePath())
	if err != nil {
		h.t.Fatal(err)
	}
	defer st.Close()
	j, err := st.Enqueue(ctx, entity, key, step, "ledger.csv", "h")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, "9001")
	}
	if err != nil {
		h.t.Fatal(err)
	}
}

// compare writes the run folder of a `utility compare` of the two files.
func (h *ledgerHotel) compare(run, kind, csv, report string, readAt time.Time, rows ...utility.CompareRow) {
	h.t.Helper()
	csvHash, _ := utility.FileHash(csv)
	reportHash, _ := utility.FileHash(report)
	c := map[string]any{"kind": kind, "csvFile": csv, "csvHash": csvHash, "report": report, "reportHash": reportHash, "rows": rows, "summary": map[string]int{}}
	if !readAt.IsZero() {
		c["readAt"] = readAt.UTC().Format(time.RFC3339)
	}
	raw, _ := json.Marshal(c)
	dir := filepath.Join(h.dir, "runs", run)
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "compare.json"), raw, 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// ledger is one ledger as Verify shows it now; the check follows it when the others pass.
func (h *ledgerHotel) ledger(kind string) LedgerView {
	h.t.Helper()
	r, err := h.a.Verify()
	if err != nil {
		h.t.Fatal(err)
	}
	if len(r.Ledgers) != 3 {
		h.t.Fatalf("want 3 ledgers: %+v", r.Ledgers)
	}
	for _, l := range r.Ledgers {
		if l.Kind == kind {
			return l
		}
	}
	h.t.Fatalf("no %s in %+v", kind, r.Ledgers)
	return LedgerView{}
}

func (h *ledgerHotel) want(kind, situation, detail string) LedgerView {
	h.t.Helper()
	l := h.ledger(kind)
	pass := situation == monitor.LedgerMatches || situation == monitor.LedgerAccepted || situation == monitor.LedgerNotUsed
	if l.Situation != situation || l.Pass != pass || !strings.Contains(l.Detail, detail) {
		h.t.Fatalf("%s: %s %v %q, want %s %q", kind, l.Situation, l.Pass, l.Detail, situation, detail)
	}
	return l
}

func (h *ledgerHotel) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *ledgerHotel) refused(err error, text string) {
	h.t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		h.t.Fatalf("want refused with %q, got %v", text, err)
	}
}

// TestVerifyLedgers (phase 62c): Verify decides each ledger from the newest comparison with the V5
// report, the job store and the hotel's decision; nothing is read from OPERA Cloud.
func TestVerifyLedgers(t *testing.T) {
	const kind = utility.KindDeposit
	match := utility.CompareRow{Key: "100", Status: utility.Match, Report: "-1.00", CSV: "-1.00", Cloud: "-1.00"}
	differs := utility.CompareRow{Key: "101", Status: utility.CloudDiffers, Report: "-5.00", CSV: "-5.00", Cloud: "-4.00"}
	failed := utility.CompareRow{Key: "102", Status: utility.Error, Report: "-6.00", CSV: "-6.00", Problem: "not read"}
	ignored := utility.CompareRow{Key: "103", Status: utility.Ignored, Report: "-7.00", CSV: "-7.00"}
	later := time.Now().Add(time.Minute) // a comparison made after every posting of the test

	t.Run("compared, posted again, file changed", func(t *testing.T) {
		h := newLedgerHotel(t)
		csv, report := h.file("dep.csv", "v1"), h.file("dep.pdf", "r1")
		h.want(kind, monitor.LedgerNotCompared, "not compared")
		h.compare("20261101-100000", kind, csv, report, time.Time{}, match)
		h.want(kind, monitor.LedgerNotCompared, "not compared") // made before 62b: no readAt
		h.post(store.EntityDeposit, store.StepDeposit, "1")
		h.compare("20261102-100000", kind, csv, report, time.Now().Add(-time.Minute), match)
		h.want(kind, monitor.LedgerOutdated, "before the last posting")
		h.compare("20261103-100000", kind, csv, report, later, match)
		l := h.want(kind, monitor.LedgerMatches, "matches V5")
		if l.Run != "20261103-100000" || len(l.Rows) != 0 {
			t.Errorf("not the newest comparison: %+v", l)
		}
		h.file("dep.csv", "v2")
		h.want(kind, monitor.LedgerOutdated, "the CSV file changed since the comparison")
		h.file("dep.csv", "v1") // the same content again
		h.want(kind, monitor.LedgerMatches, "matches V5")
		h.file("dep.pdf", "r2")
		h.want(kind, monitor.LedgerOutdated, "the V5 report changed since the comparison")
		os.Remove(report)
		h.want(kind, monitor.LedgerOutdated, "the V5 report cannot be read (dep.pdf)")
	})

	t.Run("the file chosen on the ledger's screen counts", func(t *testing.T) {
		h := newLedgerHotel(t)
		csv, report := h.file("dep.csv", "v1"), h.file("dep.pdf", "r1")
		h.compare("20261103-100000", kind, csv, report, later, match)
		h.must(h.a.SetUtilityFile(kind, h.file("newer.csv", "v2")))
		h.want(kind, monitor.LedgerOutdated, "the CSV file changed")
		h.must(h.a.SetUtilityFile(kind, h.file("copy.csv", "v1")))
		h.want(kind, monitor.LedgerMatches, "matches V5")
	})

	t.Run("accepted with a reason", func(t *testing.T) {
		h := newLedgerHotel(t)
		csv, report := h.file("dep.csv", "v1"), h.file("dep.pdf", "r1")
		h.compare("20261103-100000", kind, csv, report, later, match, differs, failed, ignored)
		l := h.want(kind, monitor.LedgerDiffers, "2 differences (1 error), 1 line left out")
		if l.Differences != 2 || l.Errors != 1 || l.LeftOut != 1 || len(l.Rows) != 3 {
			t.Fatalf("counts: %+v", l)
		}
		h.refused(h.a.AcceptLedger(kind, l.Run, "  "), "write why")
		h.refused(h.a.AcceptLedger(kind, "20261101-100000", "ok"), "another comparison was made since")
		h.refused(h.a.AcceptLedger("room-status", l.Run, "ok"), "not a ledger")
		h.must(h.a.AcceptLedger(kind, l.Run, " corrected by hand "))
		l = h.want(kind, monitor.LedgerAccepted, "2 differences (1 error), 1 line left out, accepted: corrected by hand")
		if l.Reason != "corrected by hand" || l.DecidedAt == "" || len(l.Rows) != 3 {
			t.Errorf("accepted: %+v", l)
		}
		h.refused(h.a.AcceptLedger(kind, l.Run, "again"), "no differences to accept")

		// A new comparison with the same differences keeps it, any other difference asks again.
		h.compare("20261104-100000", kind, csv, report, later, ignored, failed, differs, match)
		h.want(kind, monitor.LedgerAccepted, "corrected by hand")
		other := differs
		other.Cloud = "-3.00"
		h.compare("20261105-100000", kind, csv, report, later, match, other, failed, ignored)
		if l = h.want(kind, monitor.LedgerDiffers, "2 differences"); l.Reason != "" || l.DecidedAt != "" {
			t.Errorf("the old reason is shown for other differences: %+v", l)
		}
		h.must(h.a.AcceptLedger(kind, l.Run, "checked"))
		h.file("dep.csv", "v2")
		h.want(kind, monitor.LedgerOutdated, "the CSV file changed")
		h.refused(h.a.AcceptLedger(kind, l.Run, "ok"), "no differences to accept")
		h.file("dep.csv", "v1")
		h.must(h.a.WithdrawLedger(kind))
		h.want(kind, monitor.LedgerDiffers, "2 differences")
	})

	t.Run("not used", func(t *testing.T) {
		h := newLedgerHotel(t)
		h.must(h.a.SetLedgerNotUsed(kind, true))
		if l := h.want(kind, monitor.LedgerNotUsed, "not used"); !l.NotUsed || l.DecidedAt == "" {
			t.Errorf("%+v", l)
		}
		h.want(utility.KindGuest, monitor.LedgerNotCompared, "not compared") // the others stay
		// V5 has money: the mark does not hide it, whatever the state of the comparison.
		csv, report := h.file("dep.csv", "v1"), h.file("dep.pdf", "r1")
		h.compare("20261103-100000", kind, csv, report, time.Time{}, match, differs)
		h.want(kind, monitor.LedgerInUse, "V5 has 2 lines")
		h.compare("20261104-100000", kind, csv, report, later, utility.CompareRow{Key: "9", Status: utility.Match, Report: "0.00"})
		h.want(kind, monitor.LedgerNotUsed, "not used")
		h.post(store.EntityDeposit, store.StepDeposit, "1")
		h.want(kind, monitor.LedgerInUse, "1 line was posted")
		h.must(h.a.SetLedgerNotUsed(kind, false))
		h.want(kind, monitor.LedgerMatches, "matches V5")
		h.refused(h.a.SetLedgerNotUsed("ooo-oos", true), "not a ledger")
	})

	t.Run("one decision per ledger", func(t *testing.T) {
		h := newLedgerHotel(t)
		csv, report := h.file("dep.csv", "v1"), h.file("dep.pdf", "r1")
		h.compare("20261103-100000", kind, csv, report, later, differs)
		h.must(h.a.AcceptLedger(kind, "20261103-100000", "ok"))
		h.must(h.a.SetLedgerNotUsed(kind, false)) // takes off only a "not used" mark
		h.want(kind, monitor.LedgerAccepted, "ok")
		h.must(h.a.SetLedgerNotUsed(kind, true))
		h.want(kind, monitor.LedgerInUse, "V5 has 1 line")
		h.must(h.a.SetLedgerNotUsed(kind, false))
		h.want(kind, monitor.LedgerDiffers, "1 difference")
	})

	t.Run("job store not readable", func(t *testing.T) {
		h := newLedgerHotel(t)
		h.must(h.a.SetLedgerNotUsed(kind, true))
		h.must(os.WriteFile(h.storePath(), []byte("not a database"), 0o644))
		h.want(kind, monitor.LedgerUnknown, "job store could not be read")
	})
}

// TestHotelLedgersKept: the decisions are in hotel.json, so they survive a restart and "Mark
// migration complete"; a hotel.json from before phase 62c loads without any.
func TestHotelLedgersKept(t *testing.T) {
	h := newLedgerHotel(t)
	before, err := os.ReadFile(filepath.Join(h.dir, hotelFile))
	h.must(err)
	if strings.Contains(string(before), "ledgers") {
		t.Fatalf("ledgers written without a decision: %s", before)
	}
	csv, report := h.file("ar.csv", "v1"), h.file("ar.pdf", "r1")
	h.must(h.a.SetUtilityFile(utility.KindAR, csv))
	h.compare("20261103-100000", utility.KindAR, csv, report, time.Now().Add(time.Minute),
		utility.CompareRow{Account: "A", Key: "1", Status: utility.NotInCloud, Report: "1.00", CSV: "1.00"})
	h.must(h.a.SetLedgerNotUsed(utility.KindGuest, true))
	h.must(h.a.SetLedgerNotUsed(utility.KindDeposit, true))
	h.must(h.a.AcceptLedger(utility.KindAR, "20261103-100000", "paid in V5"))

	extract, avail := h.file("future.csv", "x"), h.file("detail_avail.txt", "x")
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(extract, old, old)
	h.must(h.a.SetAvailabilityInputs(AvailabilityFiles{Report: avail}))
	h.must(h.a.SetTrackingFiles(extract, ""))
	st, err := store.Open(h.storePath()) // the guests in house (62g): none
	h.must(err)
	h.must(st.ReplaceInHouseReadback(context.Background(), "r1", "2026-11-09", nil))
	st.Close()
	h.must(h.a.SetNoGuestsInHouse(true))
	card, err := h.a.MarkComplete("HRSSG")
	h.must(err)
	for _, s := range []string{"Guest ledger: not used", "Deposit ledger: not used", "AR ledger: 1 difference, accepted: paid in V5"} {
		if !strings.Contains(card.Completed.Summary, s) {
			t.Errorf("summary %q lacks %q", card.Completed.Summary, s)
		}
	}

	b, _ := hotelsApp(t, h.root) // the app started again
	got := b.hotel.Ledgers
	if len(got) != 3 || !got[utility.KindGuest].NotUsed || !got[utility.KindDeposit].NotUsed || got[utility.KindAR].Reason != "paid in V5" ||
		got[utility.KindAR].Run != "20261103-100000" || got[utility.KindAR].Fingerprint == "" || b.hotel.Completed == nil {
		t.Fatalf("after a restart: %+v", b.hotel)
	}
	for _, l := range ledgers {
		h.must(b.WithdrawLedger(l.kind))
	}
	raw, _ := os.ReadFile(filepath.Join(h.dir, hotelFile))
	if strings.Contains(string(raw), "ledgers") || !strings.Contains(string(raw), "completed") {
		t.Errorf("after withdrawing: %s", raw)
	}
}
