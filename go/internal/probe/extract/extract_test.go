package extract

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"oxi2ohip/internal/probe/store"
	"oxi2ohip/internal/v5extract"
)

// fakeV5 is a SQLite stand-in for the V5 objects the built-in queries read. It has a guest
// column on purpose: the probe must drop it.
func fakeV5(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "v5.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`CREATE TABLE businessdate (resort TEXT, business_date TEXT, state TEXT)`,
		`INSERT INTO businessdate VALUES ('HRSSG', '2026-12-10', 'CLOSED'), ('HRSSG', '2026-12-11', 'OPEN'), ('OTHER', '2026-12-01', 'OPEN')`,
		`CREATE TABLE reservation_general_view (resort TEXT, resv_name_id INTEGER, confirmation_no INTEGER,
			computed_resv_status TEXT, resv_status TEXT, arrival TEXT, departure TEXT, adults INTEGER, children INTEGER,
			share_amount REAL, rate_code TEXT, block_code TEXT, room_category_label TEXT, booked_room_category_label TEXT,
			room TEXT, share_id INTEGER, share_yn TEXT, guest_name TEXT, payment_method TEXT, guest_first_name TEXT,
			company_name TEXT, travel_agent_name TEXT, group_name TEXT)`,
		`INSERT INTO reservation_general_view VALUES
			('HRSSG', 7900001, 8900001, 'RESERVED', 'RESERVED', '2026-12-20', '2026-12-22', 2, 0, 100, 'BAR', NULL, 'SK', 'SK', NULL, NULL, 'N', 'Guest A', 'CA', 'First', 'Company', NULL, NULL),
			('HRSSG', 7900002, 8900002, 'RESERVED', 'RESERVED', '2026-12-11', '2026-12-12', 1, 0, 80.5, 'BAR', 'GRP1', 'DK', 'DK', NULL, NULL, 'N', 'Guest B', 'CA', 'First', 'Company', NULL, NULL),
			('HRSSG', 7900003, 8900003, 'DUE OUT', 'CHECKED IN', '2026-12-09', '2026-12-11', 1, 1, 0, 'BAR', NULL, 'SK', 'SK', '101', 55, 'Y', 'Guest C', 'CA', 'First', 'Company', NULL, NULL),
			('HRSSG', 7900004, 8900004, 'RESERVED', 'RESERVED', '2026-12-01', '2026-12-03', 1, 0, 0, 'BAR', NULL, 'SK', 'SK', NULL, NULL, 'N', 'Old', 'CA', 'First', 'Company', NULL, NULL),
			('OTHER', 7900005, 8900005, 'RESERVED', 'RESERVED', '2026-12-20', '2026-12-21', 1, 0, 0, 'BAR', NULL, 'SK', 'SK', NULL, NULL, 'N', 'Other hotel', 'CA', 'First', 'Company', NULL, NULL)`,
		`CREATE TABLE allotment_detail (allotment_header_id INTEGER, allotment_detail_id INTEGER, resort TEXT,
			allotment_code TEXT, room_category TEXT, allotment_date TEXT, to_sell INTEGER, sold INTEGER, released INTEGER,
			balance INTEGER, rate_amount_1 REAL, rate_amount_2 REAL, rate_amount_3 REAL, rate_amount_4 REAL)`,
		`INSERT INTO allotment_detail VALUES
			(1, 11, 'HRSSG', 'GRP1', 'DK', '2026-12-11', 10, 1, 0, 9, 150, 170, NULL, NULL),
			(1, 12, 'HRSSG', 'GRP1', 'DK', '2026-12-12', 10, 0, 0, 10, 150, 170, NULL, NULL),
			(1, 10, 'HRSSG', 'GRP1', 'DK', '2026-12-10', 10, 0, 0, 10, 150, 170, NULL, NULL)`,
		`CREATE TABLE "allotment$header" (allotment_code TEXT, end_date TEXT, booking_status TEXT)`,
		`INSERT INTO "allotment$header" VALUES ('GRP1', '2026-12-12', 'DEF'), ('GRP2', '2026-12-20', 'CXL'),
			('GRP3', '2026-12-20', 'TENT'), ('OLD', '2026-12-01', 'DEF')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// sqliteDialect makes the connection query-only, so a test fails if the extractor ever writes.
func sqliteDialect() Dialect { return Dialect{ReadOnly: "PRAGMA query_only = ON"} }

func openStore(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func options(out string) Options {
	return Options{Resort: "HRSSG", Kinds: []Kind{Future, Inhouse, Block}, OutDir: out, History: true, Timeout: time.Minute,
		RowLimit: 1000, Dialect: sqliteDialect(), Now: func() time.Time { return time.Date(2026, 12, 11, 9, 30, 0, 0, time.UTC) }}
}

func TestRunWritesToolReadableCSVs(t *testing.T) {
	src, db, out := fakeV5(t), openStore(t), t.TempDir()
	bdate, results, err := Run(context.Background(), src, db, options(out))
	if err != nil {
		t.Fatal(err)
	}
	if bdate != "2026-12-11" {
		t.Errorf("business date %s, want 2026-12-11", bdate)
	}
	want := map[Kind]int{Future: 3, Inhouse: 1, Block: 2}
	for _, r := range results {
		if r.Err != nil {
			t.Errorf("%s: %v", r.Kind, r.Err)
			continue
		}
		if r.Rows != want[r.Kind] {
			t.Errorf("%s: %d rows, want %d", r.Kind, r.Rows, want[r.Kind])
		}
		b, err := os.ReadFile(r.CSV)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToUpper(string(b)), "GUEST") {
			t.Errorf("%s: guest data in the CSV", r.Kind)
		}
	}
	rows, err := v5extract.Load(filepath.Join(out, "Inhouse.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if r := rows[0]; r.Confirmation != "8900003" || r.ShareID != "55" || r.ShareYN != "Y" || r.Arrival != "2026-12-09" || r.Room != "101" {
		t.Errorf("in-house line read back as %+v", r)
	}
	hist, _ := filepath.Glob(filepath.Join(out, "history", "20261211_093000_*.csv"))
	if len(hist) != 3 {
		t.Errorf("history copies %v, want 3", hist)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM extract_reservation`).Scan(&n)
	if n != 4 {
		t.Errorf("%d reservation rows stored, want 4", n)
	}
	db.QueryRow(`SELECT COUNT(*) FROM extract_block_night WHERE allotment_code = 'GRP1' AND allotment_date >= '2026-12-11'`).Scan(&n)
	if n != 2 {
		t.Errorf("%d block nights stored, want 2", n)
	}
	var amount string
	db.QueryRow(`SELECT row_json FROM extract_block_night WHERE allotment_date = '2026-12-11'`).Scan(&amount)
	if !strings.Contains(amount, `"RATE_AMOUNT_1":"150"`) {
		t.Errorf("block row %s", amount)
	}
}

func TestRowLimitStopsTheKind(t *testing.T) {
	src, db, out := fakeV5(t), openStore(t), t.TempDir()
	o := options(out)
	o.RowLimit, o.Kinds = 1, []Kind{Future}
	_, results, err := Run(context.Background(), src, db, o)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "more than 1 rows") {
		t.Fatalf("want a row limit error, got %v", results[0].Err)
	}
	if _, err := os.Stat(filepath.Join(out, "Future_Reservation.csv")); !os.IsNotExist(err) {
		t.Error("a partial CSV was written")
	}
	var msg string
	db.QueryRow(`SELECT error FROM extract_run`).Scan(&msg)
	if msg == "" {
		t.Error("the run's error is not recorded")
	}
}

func TestQueryDirReplacesBuiltin(t *testing.T) {
	src, db, out, dir := fakeV5(t), openStore(t), t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "businessdate.sql"), []byte(`SELECT '2026-12-01' AS d -- the hotel's own`), 0o644)
	o := options(out)
	o.QueryDir, o.Kinds = dir, []Kind{Future}
	bdate, results, err := Run(context.Background(), src, db, o)
	if err != nil {
		t.Fatal(err)
	}
	if bdate != "2026-12-01" || results[0].Rows != 5 {
		t.Errorf("business date %s rows %d, want 2026-12-01 and 5", bdate, results[0].Rows)
	}
}

// A hotel's own SQL that selects everything still gives no guest column.
func TestGuestColumnsAreDropped(t *testing.T) {
	src, db, out, dir := fakeV5(t), openStore(t), t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "future.sql"), []byte(`SELECT * FROM reservation_general_view WHERE resort = :resort`), 0o644)
	guest := []string{"GUEST_NAME", "PAYMENT_METHOD", "GUEST_FIRST_NAME", "COMPANY_NAME", "TRAVEL_AGENT_NAME", "GROUP_NAME"}
	o := options(out)
	o.QueryDir, o.Kinds = dir, []Kind{Future}
	_, results, err := Run(context.Background(), src, db, o)
	if err != nil || results[0].Err != nil {
		t.Fatal(err, results[0].Err)
	}
	if d := results[0].Dropped; !reflect.DeepEqual(d, guest) {
		t.Errorf("dropped %v, want %v", d, guest)
	}
	b, _ := os.ReadFile(results[0].CSV)
	for _, v := range []string{"GUEST", "COMPANY", "FIRST", ",CA,"} {
		if strings.Contains(strings.ToUpper(string(b)), v) {
			t.Errorf("guest data %s in the CSV", v)
		}
	}
}

func TestNoBusinessDateStops(t *testing.T) {
	src, db, out := fakeV5(t), openStore(t), t.TempDir()
	o := options(out)
	o.Resort = "NONE"
	if _, _, err := Run(context.Background(), src, db, o); err == nil || !strings.Contains(err.Error(), "no open business date") {
		t.Fatalf("want a business date error, got %v", err)
	}
}

func TestMissingColumnIsAnError(t *testing.T) {
	src, db, out, dir := fakeV5(t), openStore(t), t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "future.sql"), []byte(`SELECT resv_name_id FROM reservation_general_view WHERE resort = :resort`), 0o644)
	o := options(out)
	o.QueryDir, o.Kinds = dir, []Kind{Future}
	_, results, _ := Run(context.Background(), src, db, o)
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "CONFIRMATION_NO") {
		t.Fatalf("want a missing column error, got %v", results[0].Err)
	}
}

func TestReadOnlySQL(t *testing.T) {
	ok := []string{
		"SELECT 1 FROM dual",
		"  -- note\nselect a from b;  ",
		"WITH x AS (SELECT 1 FROM dual) SELECT * FROM x",
		"SELECT update_date, 'DELETE' AS word FROM t", // a column name and a literal are not statements
		"/* hotel SQL */ SELECT a FROM b WHERE c = 'x;y'",
	}
	for _, q := range ok {
		if _, err := ReadOnlySQL(q); err != nil {
			t.Errorf("%q refused: %v", q, err)
		}
	}
	bad := []string{
		"", "DELETE FROM reservation_name", "UPDATE t SET a = 1", "SELECT 1 FROM dual; DROP TABLE t",
		"SELECT * FROM t FOR UPDATE", "BEGIN pms_p.initialize('a','b','c'); END;",
		"WITH x AS (SELECT 1 FROM dual) DELETE FROM t", "INSERT INTO t SELECT * FROM u", "SELECT 1 FROM dual\n/*x*/ ; COMMIT",
	}
	for _, q := range bad {
		if _, err := ReadOnlySQL(q); err == nil {
			t.Errorf("%q accepted", q)
		}
	}
}

func TestBuiltinQueriesAreReadOnly(t *testing.T) {
	for _, n := range []string{"businessdate", "future", "inhouse", "block", "blockcount"} {
		q, err := BuiltinSQL(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadOnlySQL(q); err != nil {
			t.Errorf("%s.sql: %v", n, err)
		}
	}
}

// pms_p.initialize sets the hotel for the whole session (user, 2026-12-14): it must run on the
// same connection as the queries, before them. The stand-in init creates a temporary table
// that only that session sees.
func TestInitRunsOnTheQuerySession(t *testing.T) {
	src, db, out, dir := fakeV5(t), openStore(t), t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "future.sql"), []byte(`SELECT r.* FROM reservation_general_view r
		JOIN session_ctx s ON s.hotel = r.resort WHERE r.arrival >= :business_date`), 0o644)
	o := options(out)
	o.QueryDir, o.Kinds = dir, []Kind{Future}
	o.Dialect.Init, o.Dialect.InitArgs = `CREATE TEMP TABLE session_ctx AS SELECT ? AS hotel`, []any{"HRSSG"}
	_, results, err := Run(context.Background(), src, db, o)
	if err != nil || results[0].Err != nil {
		t.Fatal(err, results[0].Err)
	}
	if results[0].Rows != 2 {
		t.Errorf("%d rows, want the 2 HRSSG arrivals", results[0].Rows)
	}
	o.Dialect.Init = `SELECT * FROM no_such_procedure`
	if _, _, err := Run(context.Background(), src, db, o); err == nil || !strings.Contains(err.Error(), "pms_p.initialize") {
		t.Errorf("a failed init must stop the run, got %v", err)
	}
}

func TestBlockCount(t *testing.T) {
	src, db, out, dir := fakeV5(t), openStore(t), t.TempDir(), t.TempDir()
	// The built-in query uses Oracle's TRUNC; the stand-in reads the same table without it.
	os.WriteFile(filepath.Join(dir, "blockcount.sql"), []byte(`SELECT COUNT(*) FROM "allotment$header"
		WHERE end_date >= :business_date AND booking_status NOT IN (:block_exclude)`), 0o644)
	o := options(out)
	o.QueryDir, o.Kinds = dir, []Kind{BlockCount}
	_, results, err := Run(context.Background(), src, db, o)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "PROBE_BLOCK_EXCLUDE") {
		t.Errorf("without the statuses want an error naming PROBE_BLOCK_EXCLUDE, got %v", results[0].Err)
	}
	o.BlockExclude = []string{"CXL", "LOS", "DEN"}
	_, results, err = Run(context.Background(), src, db, o)
	if err != nil || results[0].Err != nil {
		t.Fatal(err, results[0].Err)
	}
	if results[0].Rows != 2 || results[0].CSV != "" {
		t.Errorf("count %d csv %q, want 2 (GRP1, GRP3) and no CSV", results[0].Rows, results[0].CSV)
	}
	if _, err := expandExclude("SELECT 1 FROM t WHERE s NOT IN (:block_exclude)", []string{"X') OR 1=1 --"}); err == nil {
		t.Error("a status that is not a code must be refused")
	}
	q, _ := BuiltinSQL("blockcount")
	q, err = expandExclude(q, []string{"LOS", "CITY"})
	if err != nil || !strings.Contains(q, "NOT IN ('LOS', 'CITY')") {
		t.Errorf("expanded %q %v", q, err)
	}
	if _, err := ReadOnlySQL(q); err != nil {
		t.Errorf("built-in block count: %v", err)
	}
}
