package legacydb

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// oldSchema is the old tool's data.db structure for the tables used here (from the schema of
// Newsamples/Data/data.db, 2026-10-24; no rows). RawFile and HttpRequest are there so a test can
// show they are never read.
const oldSchema = `
CREATE TABLE "RawFile" (Id UNIQUEIDENTIFIER not null, Filename TEXT, Version TEXT, FileSize BIGINT, LastWriteTime DATETIME, ContentId TEXT, Content TEXT, CreateDateTime DATETIME default (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW')) , UpdateDateTime DATETIME, Operation TEXT, FileType TEXT, FileProcessingStatus TEXT, primary key (Id));
CREATE TABLE "HttpRequest" (Id UNIQUEIDENTIFIER not null, ProfileSrcId BIGINT, ReservationSrcId BIGINT, BlockSrcId BIGINT, RateCode TEXT, PackageCode TEXT, CreateDateTime DATETIME default (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW')) , RequestMethod TEXT, EndPoint TEXT, Request TEXT, Response TEXT, HttpResponseCode INT, StateDescription TEXT, primary key (Id));
CREATE TABLE "Profile" (SrcId BIGINT not null, DstId BIGINT, CreateDateTime DATETIME default (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW')) , UpdateDateTime DATETIME, CreateStatus TEXT, UpdateStatus TEXT, RawFileId UNIQUEIDENTIFIER, primary key (SrcId), constraint FK_PROFILE_RAW_FILE foreign key (RawFileId) references "RawFile");
CREATE TABLE "Reservation" (SrcId BIGINT not null, DstId BIGINT, DstConfirmationId BIGINT, CreateDateTime DATETIME default (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW')) , UpdateDateTime DATETIME, CreateStatus TEXT, UpdateStatus TEXT, IsShared BOOL, CompleteCombineShare BOOL, HasRateAmountShare BOOL, RawFileId UNIQUEIDENTIFIER, primary key (SrcId), constraint FK_RESERVATION_RAW_FILE foreign key (RawFileId) references "RawFile");
CREATE TABLE "Allotment" (SrcId BIGINT not null, DstId BIGINT, CreateDateTime DATETIME default (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW')) , UpdateDateTime DATETIME, CreateStatus TEXT, UpdateStatus TEXT, RawFileId UNIQUEIDENTIFIER, primary key (SrcId), constraint FK_ALLOTMENT_RAW_FILE foreign key (RawFileId) references "RawFile");
CREATE TABLE CombineShares (combineKeyId BIGINT not null, CombineSharesKey BIGINT, constraint FK8B3A6383A3E63E54 foreign key (combineKeyId) references "Reservation");
INSERT INTO RawFile (Id, Filename, Content) VALUES ('f1', 'x.xml', 'CARD-MARKER-4111');
INSERT INTO HttpRequest (Id, Request, Response) VALUES ('h1', 'CARD-MARKER-4111', 'CARD-MARKER-4111');
`

func oldDB(t *testing.T, rows string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(oldSchema + rows); err != nil {
		t.Fatal(err)
	}
	return path
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// job puts a create job in a status: "done:<id>", "failed", "pending".
func job(t *testing.T, st *store.Store, entity, src, state string) {
	t.Helper()
	ctx := context.Background()
	j, err := st.Enqueue(ctx, entity, src, store.StepCreate, "f.xml", "h")
	if err != nil || state == "pending" {
		return
	}
	j, _ = st.Begin(ctx, j)
	if id, ok := strings.CutPrefix(state, "done:"); ok {
		st.Done(ctx, j, id)
	} else {
		st.Fail(ctx, j, "refused")
	}
}

func get(t *testing.T, st *store.Store, entity, src string) store.Job {
	t.Helper()
	j, _, err := st.Get(context.Background(), entity, src, store.StepCreate)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// TestImport: Success becomes done (with the confirmation), Unknown in flight, Failed failed;
// Pending is skipped; a done job here is never changed (another ID is a conflict); a job here
// further along is kept; blocks are counted, not shared; a second import changes nothing.
func TestImport(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t, `
INSERT INTO Profile (SrcId, DstId, CreateStatus) VALUES (1, 101, 'Success'), (2, NULL, 'Failed'), (3, NULL, 'Unknown'), (4, NULL, 'Pending'), (5, 999, 'Success'), (6, NULL, 'Failed');
INSERT INTO Reservation (SrcId, DstId, DstConfirmationId, CreateStatus) VALUES (10, 900, 555, 'Success');
INSERT INTO Allotment (SrcId, DstId, CreateStatus) VALUES (77, 7, 'Success');`)
	st := newStore(t)
	job(t, st, store.EntityProfile, "2", "pending")
	job(t, st, store.EntityProfile, "5", "done:205")
	job(t, st, store.EntityProfile, "6", "done:606")

	rep, err := Import(ctx, path, st)
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Taken: 1, Failed: 1, Unknown: 1, Skipped: 1, Conflicts: 1, Kept: 1}
	if rep.Profiles != want || rep.Reservations != (Counts{Taken: 1}) || rep.Blocks != 1 ||
		len(rep.Conflicts) != 1 || rep.Conflicts[0] != (Conflict{Entity: "profile", SrcID: "5", OldTool: "999", Store: "205"}) {
		t.Fatalf("report %+v", rep)
	}
	for src, wantStatus := range map[string]store.Status{"1": store.Done, "2": store.Failed, "3": store.Inflight, "5": store.Done, "6": store.Done} {
		if j := get(t, st, store.EntityProfile, src); j.Status != wantStatus {
			t.Errorf("profile %s: %s, want %s", src, j.Status, wantStatus)
		}
	}
	if j := get(t, st, store.EntityProfile, "5"); j.DstID != "205" {
		t.Error("a done job was overwritten")
	}
	if j := get(t, st, store.EntityProfile, "3"); j.NextAction() != store.ActionVerifyThenCreate {
		t.Error("an unknown outcome must make the next post read the cloud first")
	}
	if c, _ := st.Confirmation(ctx, store.EntityReservation, "10"); c != "555" || get(t, st, store.EntityReservation, "10").DstID != "900" {
		t.Errorf("reservation 10: confirmation %q", c)
	}
	if b, _ := json.Marshal(rep); strings.Contains(string(b), "CARD-MARKER") {
		t.Error("content of RawFile or HttpRequest reached the report")
	}

	again, err := Import(ctx, path, st)
	if err != nil || again.Profiles.Taken+again.Profiles.Failed+again.Profiles.Unknown+again.Reservations.Taken != 0 {
		t.Errorf("second import %+v %v", again, err)
	}
}

// TestExport: missing records are added, a non-Success row is updated, an old Success row is
// never changed (another ID is a conflict), pending records are not written, rows the store
// does not know stay; a backup is made first; RawFile and HttpRequest are untouched.
func TestExport(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t, `
INSERT INTO Profile (SrcId, DstId, CreateStatus) VALUES (2, NULL, 'Pending'), (7, 700, 'Success');
INSERT INTO Reservation (SrcId, DstId, DstConfirmationId, CreateStatus) VALUES (10, 901, 1, 'Success');`)
	st := newStore(t)
	job(t, st, store.EntityProfile, "1", "done:101")
	job(t, st, store.EntityProfile, "2", "failed")
	job(t, st, store.EntityProfile, "3", "pending")
	job(t, st, store.EntityReservation, "10", "done:900")
	job(t, st, store.EntityReservation, "11", "done:1100")
	st.SetConfirmation(ctx, store.EntityReservation, "11", "26733512")

	rep, err := Export(ctx, st, path)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Profiles != (Counts{Taken: 2, Skipped: 1}) || rep.Reservations != (Counts{Taken: 1, Conflicts: 1}) ||
		len(rep.Conflicts) != 1 || rep.Conflicts[0].SrcID != "10" || rep.Conflicts[0].OldTool != "901" {
		t.Fatalf("report %+v", rep)
	}
	if _, err := os.Stat(rep.Backup); err != nil {
		t.Errorf("no backup: %v", err)
	}
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	defer db.Close()
	read := func(q string, args ...any) string {
		var v sql.NullString
		db.QueryRow(q, args...).Scan(&v)
		return v.String
	}
	if read(`SELECT CreateStatus || '/' || DstId FROM Profile WHERE SrcId = 1`) != "Success/101" ||
		read(`SELECT CreateStatus FROM Profile WHERE SrcId = 2`) != "Failed" ||
		read(`SELECT COUNT(*) FROM Profile WHERE SrcId = 3`) != "0" ||
		read(`SELECT DstId FROM Profile WHERE SrcId = 7`) != "700" ||
		read(`SELECT DstId FROM Reservation WHERE SrcId = 10`) != "901" ||
		read(`SELECT DstId || '/' || DstConfirmationId FROM Reservation WHERE SrcId = 11`) != "1100/26733512" {
		t.Error("old tables after export are wrong")
	}
	if read(`SELECT Content FROM RawFile WHERE Id = 'f1'`) != "CARD-MARKER-4111" || read(`SELECT COUNT(*) FROM RawFile`) != "1" || read(`SELECT COUNT(*) FROM HttpRequest`) != "1" {
		t.Error("RawFile or HttpRequest changed")
	}
}

// TestExportShares: the share columns and CombineShares rows as the old tool writes them
// (phase 18a, data_final.db): 1 or NULL, never 0; one CombineShares row per leg and V5 partner,
// also a partner not in the export; a second export adds no row; an old Success row and its
// CombineShares rows are never changed; an old Failed row gets the flags it lacked.
func TestExportShares(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t, `
INSERT INTO Reservation (SrcId, DstId, CreateStatus, IsShared) VALUES (30, 930, 'Success', NULL), (11, NULL, 'Failed', NULL);
INSERT INTO CombineShares (combineKeyId, CombineSharesKey) VALUES (30, 31);`)
	st := newStore(t)
	job(t, st, store.EntityReservation, "10", "done:900") // main, rated
	job(t, st, store.EntityReservation, "11", "done:901") // joining
	job(t, st, store.EntityReservation, "12", "done:902") // not a share
	job(t, st, store.EntityReservation, "13", "failed")   // shares with 14, not in the export
	job(t, st, store.EntityReservation, "30", "done:930") // the old tool's Success row
	st.SetShareLeg(ctx, "10", []string{"11"}, true)
	st.SetShareLeg(ctx, "11", []string{"10"}, false)
	st.SetShareLeg(ctx, "13", []string{"14"}, false)
	st.SetShareLeg(ctx, "30", []string{"32"}, true)
	j, _ := st.Enqueue(ctx, store.EntityReservation, "11", store.StepCombineShare, "f.xml", "h")
	j, _ = st.Begin(ctx, j)
	st.Done(ctx, j, "900")

	for run := 1; run <= 2; run++ {
		rep, err := Export(ctx, st, path)
		if err != nil {
			t.Fatal(err)
		}
		os.Remove(rep.Backup) // backups are named by the second
	}
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	defer db.Close()
	flags := func(src int) string {
		var v sql.NullString
		db.QueryRow(`SELECT IFNULL(IsShared, 'N') || IFNULL(CompleteCombineShare, 'N') || IFNULL(HasRateAmountShare, 'N') FROM Reservation WHERE SrcId = ?`, src).Scan(&v)
		return v.String
	}
	for src, want := range map[int]string{10: "111", 11: "11N", 12: "NNN", 13: "1NN", 30: "NNN"} {
		if got := flags(src); got != want {
			t.Errorf("reservation %d flags %s, want %s", src, got, want)
		}
	}
	var pairs []string
	rows, _ := db.Query(`SELECT combineKeyId || '>' || CombineSharesKey FROM CombineShares ORDER BY 1`)
	for rows.Next() {
		var p string
		rows.Scan(&p)
		pairs = append(pairs, p)
	}
	rows.Close()
	if strings.Join(pairs, " ") != "10>11 11>10 13>14 30>31" {
		t.Errorf("CombineShares %v", pairs)
	}
}

// TestExportLocked: a running old tool (holding the write lock) stops the export before any
// change, with the next step in the message.
func TestExportLocked(t *testing.T) {
	path := oldDB(t, "")
	hold, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	defer hold.Close()
	conn, _ := hold.Conn(context.Background())
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	st := newStore(t)
	job(t, st, store.EntityProfile, "1", "done:101")
	if _, err := Export(context.Background(), st, path); err == nil || !strings.Contains(err.Error(), "close the old tool first") {
		t.Errorf("err %v", err)
	}
	conn.ExecContext(context.Background(), `ROLLBACK`)
}

// TestRoundTrip: what one store exports, a fresh store imports with the same cloud IDs.
func TestRoundTrip(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t, "")
	a := newStore(t)
	job(t, a, store.EntityProfile, "1", "done:101")
	job(t, a, store.EntityReservation, "10", "done:900")
	if _, err := Export(ctx, a, path); err != nil {
		t.Fatal(err)
	}
	b := newStore(t)
	rep, err := Import(ctx, path, b)
	if err != nil || rep.Profiles.Taken != 1 || rep.Reservations.Taken != 1 {
		t.Fatalf("import %+v %v", rep, err)
	}
	if get(t, b, store.EntityProfile, "1").DstID != "101" || get(t, b, store.EntityReservation, "10").DstID != "900" {
		t.Error("cloud IDs lost on the way")
	}
}

// TestNotLegacy: a file without the old tables is refused.
func TestNotLegacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other.db")
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	db.Exec(`CREATE TABLE x (a)`)
	db.Close()
	if _, err := Import(context.Background(), path, newStore(t)); err == nil || !strings.Contains(err.Error(), "not an old-tool data.db") {
		t.Errorf("err %v", err)
	}
}
