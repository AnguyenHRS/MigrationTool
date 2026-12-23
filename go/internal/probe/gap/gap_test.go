package gap

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"oxi2ohip/internal/probe/capture"
	"oxi2ohip/internal/probe/store"
)

const samples = "../../../../testdata/samples"

func setup(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func exec(t *testing.T, db *store.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func addRecord(t *testing.T, db *store.DB, txn int64, r store.Record) {
	t.Helper()
	_, _, err := db.AddMessage(context.Background(), store.Message{Source: "test", Property: "HRSSG", TransactionID: txn,
		Kind: r.Kind, V5ID: r.V5ID, BodyHash: r.V5ID, XMLMasked: []byte("<x/>"), Records: []store.Record{r}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCheckReservations(t *testing.T) {
	db := setup(t)
	exec(t, db, `INSERT INTO extract_run (id, started_at, finished_at, resort, business_date, kind) VALUES
		(1, 'a', 'b', 'HRSSG', '2026-12-11', 'future'), (2, 'a', 'b', 'HRSSG', '2026-12-11', 'inhouse'),
		(3, 'a', '', 'HRSSG', '2026-12-12', 'future')`) // run 3 never finished: not used
	exec(t, db, `INSERT INTO extract_reservation (run_id, confirmation_no, resv_status, arrival, departure, room_type, rate_code, block_code) VALUES
		(1, '100', 'RESERVED', '2026-12-20', '2026-12-22', 'SK', 'BAR', ''),
		(1, '102', 'RESERVED', '2026-12-20', '2026-12-23', 'SK', 'BAR', ''),
		(1, '110', 'RESERVED', '2026-12-20', '2026-12-22', 'SK', 'BAR', ''),
		(1, '200', 'RESERVED', '2026-12-20', '2026-12-22', 'SK', 'BAR', ''),
		(2, '300', 'CHECKED IN', '2026-12-09', '2026-12-12', 'DK', 'BAR', ''),
		(2, '301', 'CHECKED IN', '2026-12-09', '2026-12-12', 'DK', 'CORP', '')`)
	addRecord(t, db, 1, store.Record{Kind: "reservation", V5ID: "102", Status: "RESERVED", Arrival: "2026-12-20", Departure: "2026-12-22", RoomType: "SK", RateCode: "BAR"})
	addRecord(t, db, 2, store.Record{Kind: "reservation", V5ID: "200", Status: "RESERVED", Arrival: "2026-12-20", Departure: "2026-12-22", RoomType: "sk", RateCode: "BAR"})
	addRecord(t, db, 3, store.Record{Kind: "reservation", V5ID: "300", Status: "RESERVED", Arrival: "2026-12-09", Departure: "2026-12-12", RoomType: "DK", RateCode: "BAR"})
	addRecord(t, db, 4, store.Record{Kind: "reservation", V5ID: "301", Status: "INHOUSE", Arrival: "2026-12-09", Departure: "2026-12-12", RoomType: "DK", RateCode: "SHARE"})
	addRecord(t, db, 5, store.Record{Kind: "reservation", V5ID: "400", Status: "RESERVED", Arrival: "2026-12-25", Departure: "2026-12-26"})
	addRecord(t, db, 6, store.Record{Kind: "reservation", V5ID: "401", Status: "CANCELED", Arrival: "2026-12-25", Departure: "2026-12-26"})

	out := t.TempDir()
	rep, err := Check(context.Background(), db, Options{OutDir: out, MergeGap: 1})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range rep.Gaps {
		got = append(got, g.V5ID+" "+g.Gap+" "+g.Field)
	}
	want := []string{"100 missing_in_oxi ", "102 differs departure", "110 missing_in_oxi ", "300 differs status", "400 not_in_extract "}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("gaps\n got %q\nwant %q", got, want)
	}
	if !reflect.DeepEqual(rep.Ranges, [][2]string{{"100", "102"}, {"110", "110"}, {"300", "300"}}) {
		t.Errorf("ranges %v", rep.Ranges)
	}
	if rep.BusinessDate != "2026-12-11" {
		t.Errorf("business date %s", rep.BusinessDate)
	}
	b, err := os.ReadFile(filepath.Join(out, "resync_reservations.csv"))
	if err != nil || string(b) != "FROM,TO\n100,102\n110,110\n300,300\n" {
		t.Errorf("resync file %q %v", b, err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM sync_gap WHERE check_id = ?`, rep.CheckID).Scan(&n)
	if n != len(want) {
		t.Errorf("%d gaps stored", n)
	}
	st, _ := db.Status(context.Background())
	if st.LastCheckGaps != len(want) || st.GapsByKind["reservation missing_in_oxi"] != 2 {
		t.Errorf("status %+v", st)
	}
}

func TestCheckBlocks(t *testing.T) {
	db := setup(t)
	body, err := os.ReadFile(filepath.Join(samples, "block", "EAS211125X.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&capture.Ingester{DB: db}).Ingest(context.Background(), capture.Input{Body: body, Source: "test"}); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO extract_run (id, started_at, finished_at, resort, business_date, kind) VALUES (1, 'a', 'b', 'X', '2025-11-21', 'block')`)
	exec(t, db, `INSERT INTO extract_block_night (run_id, allotment_code, room_category, allotment_date, to_sell, sold) VALUES
		(1, 'EAS211125X', 'DXAT', '2025-11-21', '22', '22'),
		(1, 'EAS211125X', 'DXAT', '2025-11-22', '22', '20'),
		(1, 'NEWBLOCK', 'DXAT', '2025-11-25', '5', '0')`)

	rep, err := Check(context.Background(), db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Gaps) != 1 || rep.Gaps[0].V5ID != "NEWBLOCK" || rep.Gaps[0].Gap != MissingInOXI {
		t.Errorf("without the grid check want only NEWBLOCK missing, got %+v", rep.Gaps)
	}
	if len(rep.Blocks) != 1 || rep.Blocks[0].Start != "2025-11-25" {
		t.Errorf("blocks to resync %+v", rep.Blocks)
	}

	rep, err = Check(context.Background(), db, Options{Grid: true})
	if err != nil {
		t.Fatal(err)
	}
	var sold bool
	for _, g := range rep.Gaps {
		if g.V5ID == "EAS211125X" && g.Field == "DXAT|2025-11-22 sold" && g.XMLValue == "22" && g.DBValue == "20" {
			sold = true
		}
		if g.V5ID == "EAS211125X" && strings.HasPrefix(g.Field, "DXAT|2025-11-21") {
			t.Errorf("an equal night is reported: %+v", g)
		}
	}
	if !sold {
		t.Errorf("the sold difference on 2025-11-22 is not reported: %+v", rep.Gaps)
	}
}

func TestNoExtract(t *testing.T) {
	if _, err := Check(context.Background(), setup(t), Options{}); err == nil {
		t.Error("want an error without an extract")
	}
}

func TestBlockCount(t *testing.T) {
	db := setup(t)
	exec(t, db, `INSERT INTO extract_run (id, started_at, finished_at, resort, business_date, kind, row_count) VALUES
		(1, 'a', 'b', 'HRSSG', '2026-12-11', 'blockcount', 3)`)
	addRecord(t, db, 1, store.Record{Kind: "block", V5ID: "A", Status: "DEF", Arrival: "2026-12-10", Departure: "2026-12-12"})
	addRecord(t, db, 2, store.Record{Kind: "block", V5ID: "B", Status: "CANCEL", Arrival: "2026-12-10", Departure: "2026-12-20"})
	addRecord(t, db, 3, store.Record{Kind: "block", V5ID: "C", Status: "DEF", Arrival: "2026-12-01", Departure: "2026-12-11"})
	rep, err := Check(context.Background(), db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.BlockCountV5 != 3 || rep.BlockCountOXI != 1 {
		t.Errorf("counts V5 %d OXI %d, want 3 and 1", rep.BlockCountV5, rep.BlockCountOXI)
	}
	if len(rep.Gaps) != 1 || rep.Gaps[0].Gap != CountDiffers || len(rep.Blocks) != 0 {
		t.Errorf("gaps %+v blocks %+v", rep.Gaps, rep.Blocks)
	}
}
