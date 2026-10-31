package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// v1Store writes a version 1 store (as the tool made before 2026-10-23) with one done profile.
func v1Store(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{schema, `PRAGMA user_version = 1`,
		`INSERT INTO jobs (entity, src_id, step, status, dst_id, file, file_hash, updated_at) VALUES ('profile','11','create','done','7001','a.xml','h1','2026-10-01T00:00:00Z')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// TestMigrateV1: a version 1 store opens as version 2 with its jobs kept; read-only it is read
// as it is.
func TestMigrateV1(t *testing.T) {
	ctx := context.Background()
	path := v1Store(t)
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("read-only v1: %v", err)
	}
	if id, ok, _ := ro.DstID(ctx, EntityProfile, "11"); !ok || id != "7001" {
		t.Errorf("v1 read %q %v", id, ok)
	}
	ro.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	st.db.QueryRow(`PRAGMA user_version`).Scan(&v)
	var src, dst, status, created string
	err = st.db.QueryRow(`SELECT SrcId, DstId, CreateStatus, CreateDateTime FROM Profile`).Scan(&src, &dst, &status, &created)
	var stays int
	if e := st.db.QueryRow(`SELECT COUNT(*) FROM Stay`).Scan(&stays); e != nil {
		t.Errorf("Stay view: %v", e)
	}
	if v != schemaVersion || err != nil || src != "11" || dst != "7001" || status != "Success" || created != "2026-10-01T00:00:00Z" {
		t.Errorf("v%d Profile %s %s %s %s %v", v, src, dst, status, created, err)
	}
}

// TestShareFlagsBothLegs: the joining leg is shared from its combineShare job on; the main leg
// once the job is done and holds its cloud ID (phase 18a).
func TestShareFlagsBothLegs(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	create := func(src, dst string) {
		j, _ := st.Enqueue(ctx, EntityReservation, src, StepCreate, src+".xml", "h"+src)
		j, _ = st.Begin(ctx, j)
		st.Done(ctx, j, dst)
	}
	create("10", "900") // main
	create("11", "901") // joining
	create("12", "902") // not a share
	flags := func() map[string][2]bool {
		rows, err := st.db.Query(`SELECT SrcId, IsShared, CompleteCombineShare FROM Reservation`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string][2]bool{}
		for rows.Next() {
			var src string
			var shared, complete bool
			if err := rows.Scan(&src, &shared, &complete); err != nil {
				t.Fatal(err)
			}
			got[src] = [2]bool{shared, complete}
		}
		return got
	}
	j, _ := st.Enqueue(ctx, EntityReservation, "11", StepCombineShare, "11.xml", "h11")
	j, _ = st.Begin(ctx, j)
	if got := flags(); got["10"] != [2]bool{} || got["11"] != [2]bool{true, false} || got["12"] != [2]bool{} {
		t.Errorf("in flight %v", got)
	}
	if _, err := st.Done(ctx, j, "900"); err != nil {
		t.Fatal(err)
	}
	if got := flags(); got["10"] != [2]bool{true, true} || got["11"] != [2]bool{true, true} || got["12"] != [2]bool{} {
		t.Errorf("done %v", got)
	}
}

// TestEntityViews: the original column names and statuses; UpdateStatus is the worst later step;
// Reservation carries the confirmation number and the share flags; RawFileId joins on file+hash.
func TestEntityViews(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	done := func(entity, src, step, dst string) {
		j, _ := st.Enqueue(ctx, entity, src, step, src+".xml", "h"+src)
		j, _ = st.Begin(ctx, j)
		st.Done(ctx, j, dst)
	}
	done(EntityReservation, "1", StepCreate, "900")
	done(EntityReservation, "1", StepRouting, "900")
	j, _ := st.Enqueue(ctx, EntityReservation, "1", StepCombineShare, "1.xml", "h1")
	st.Wait(ctx, j, []string{"2"})
	f, _ := st.Enqueue(ctx, EntityReservation, "2", StepCreate, "2.xml", "h2")
	f, _ = st.Begin(ctx, f)
	st.Fail(ctx, f, "postReservation: HTTP 400")
	st.Enqueue(ctx, EntityBlock, "B1", StepCreate, "b.xml", "hb")
	st.SetConfirmation(ctx, EntityReservation, "1", "26729634")
	st.RecordFile(ctx, FileInfo{Filename: "1.xml", Hash: "h1", Type: "Reservation", Version: "reservation.fidelio.5.0", Size: 10, LastWriteTime: time.Now()})

	type row struct {
		src, create      string
		dst, upd, conf   sql.NullString
		shared, complete bool
		raw              sql.NullString
	}
	rows, err := st.db.Query(`SELECT SrcId, DstId, CreateStatus, UpdateStatus, DstConfirmationId, IsShared, CompleteCombineShare, RawFileId FROM Reservation ORDER BY SrcId`)
	if err != nil {
		t.Fatal(err)
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.src, &r.dst, &r.create, &r.upd, &r.conf, &r.shared, &r.complete, &r.raw); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	rows.Close()
	if len(got) != 2 {
		t.Fatalf("rows %+v", got)
	}
	a, b := got[0], got[1]
	if a.dst.String != "900" || a.create != "Success" || a.upd.String != "Waiting" || a.conf.String != "26729634" || !a.shared || a.complete || !a.raw.Valid {
		t.Errorf("reservation 1 %+v", a)
	}
	if b.dst.Valid || b.create != "Failed" || b.upd.Valid || b.conf.Valid || b.shared || b.raw.Valid {
		t.Errorf("reservation 2 %+v", b)
	}
	var status string
	if err := st.db.QueryRow(`SELECT CreateStatus FROM Allotment WHERE SrcId = 'B1'`).Scan(&status); err != nil || status != "Pending" {
		t.Errorf("allotment %q %v", status, err)
	}
	if c, _ := st.Confirmation(ctx, EntityReservation, "1"); c != "26729634" {
		t.Errorf("confirmation %q", c)
	}
}

// TestRawFile: Create the first time a name is seen, Update with new content, the same content
// again adds nothing; the status follows the create jobs of the file.
func TestRawFile(t *testing.T) {
	ctx := context.Background()
	st, _ := Open(filepath.Join(t.TempDir(), "store.db"))
	defer st.Close()
	f := FileInfo{Filename: "p.xml", Hash: "h1", Type: "Profile"}
	st.RecordFile(ctx, f)
	st.RecordFile(ctx, f)
	f.Hash = "h2"
	st.RecordFile(ctx, f)
	j, _ := st.Enqueue(ctx, EntityProfile, "5", StepCreate, "p.xml", "h2")
	j, _ = st.Begin(ctx, j)
	st.Done(ctx, j, "7005")
	if err := st.UpdateFileStatuses(ctx); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.db.Query(`SELECT ContentHash, Operation, FileProcessingStatus FROM RawFile ORDER BY ContentHash`)
	var got []string
	for rows.Next() {
		var h, op, s string
		rows.Scan(&h, &op, &s)
		got = append(got, h+":"+op+":"+s)
	}
	rows.Close()
	if strings.Join(got, ",") != "h1:Create:Pending,h2:Update:Done" {
		t.Errorf("RawFile %v", got)
	}
	var cols []string
	r, _ := st.db.Query(`SELECT name FROM pragma_table_info('RawFile')`)
	for r.Next() {
		var n string
		r.Scan(&n)
		cols = append(cols, n)
	}
	r.Close()
	if strings.Contains(strings.Join(cols, ","), "Content,") || strings.HasSuffix(strings.Join(cols, ","), ",Content") {
		t.Errorf("RawFile has a content column: %v", cols)
	}
}

// TestRecordCall: the call is linked to its job, the query string is dropped, a card number
// and a token in the problem text are masked, and nothing of them reaches the file.
func TestRecordCall(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	st, _ := Open(path)
	const token = "tok_9f8e7d6c5b4a"
	st.SetSecrets([]string{token, "ab"})
	err := st.RecordCall(ctx, Call{RunID: "r1", Job: JobRef{Entity: EntityReservation, SrcID: "30081651", Step: StepCreate},
		Time: time.Now(), Method: "POST", Path: "/rsv/v1/hotels/HRSSG/reservations?surname=Smith", Status: 400, Duration: 1500 * time.Millisecond,
		Problem: "card 4111 1111 1111 1111 with " + token + " refused"})
	if err != nil {
		t.Fatal(err)
	}
	st.RecordCall(ctx, Call{RunID: "r1", Time: time.Now(), Method: "POST", Path: "/oauth/v1/tokens", Status: 200})
	var resv sql.NullString
	var prof sql.NullString
	var ep, desc string
	var ms int
	st.db.QueryRow(`SELECT ReservationSrcId, ProfileSrcId, EndPoint, StateDescription, DurationMs FROM HttpRequest WHERE HttpResponseCode = 400`).Scan(&resv, &prof, &ep, &desc, &ms)
	if resv.String != "30081651" || prof.Valid || ep != "/rsv/v1/hotels/HRSSG/reservations" || ms != 1500 ||
		strings.Contains(desc, token) || strings.Contains(desc, "4111 1111") || !strings.Contains(desc, "[token]") || !strings.Contains(desc, "XXXXXXXXXXXX1111") {
		t.Errorf("row %v %v %q %q %d", resv, prof, ep, desc, ms)
	}
	if n, _ := st.CallCount(ctx, "r1"); n[400] != 1 || n[200] != 1 {
		t.Errorf("counts %v", n)
	}
	st.Close()
	raw, _ := os.ReadFile(path)
	wal, _ := os.ReadFile(path + "-wal")
	for _, b := range [][]byte{raw, wal} {
		if strings.Contains(string(b), token) || strings.Contains(string(b), "4111 1111 1111 1111") || strings.Contains(string(b), "Smith") {
			t.Error("a token, card number or query value reached the store file")
		}
	}
}
