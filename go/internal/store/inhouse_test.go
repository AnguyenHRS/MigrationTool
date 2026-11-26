package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// TestInHouseReadback: a Refresh replaces the whole list and keeps the business date; a
// read-only store of version 14 has none and is not changed.
func TestInHouseReadback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if read, rows, err := st.InHouseReadback(ctx); err != nil || read != nil || rows != nil {
		t.Fatalf("before a Refresh: %v %v %v", read, rows, err)
	}
	first := []Readback{{DstID: "1", PMSID: "7001", Arrival: "2026-11-20", Departure: "2026-11-28", Status: "InHouse", Room: "0101"},
		{DstID: "2", PMSID: "7002", Arrival: "2026-11-21", Departure: "2026-11-27", Status: "InHouse", Room: "0102"}}
	if err := st.ReplaceInHouseReadback(ctx, "run1", "2026-11-25", first); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceInHouseReadback(ctx, "run2", "2026-11-26", first[1:]); err != nil {
		t.Fatal(err)
	}
	read, rows, err := st.InHouseReadback(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if read == nil || read.Run != "run2" || read.Count != 1 || read.BusinessDate != "2026-11-26" || read.ReadAt == "" {
		t.Errorf("read %+v", read)
	}
	if len(rows) != 1 || rows[0].DstID != "2" || rows[0].Room != "0102" || rows[0].PMSID != "7002" {
		t.Errorf("rows %+v", rows)
	}
	st.Close()

	// A version 14 store, opened read-only: no in-house read-back, nothing changed.
	old := filepath.Join(t.TempDir(), "old.db")
	o, err := Open(old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.db.Exec(`DROP TABLE inhouse_readback; DROP TABLE inhouse_read; PRAGMA user_version = 14`); err != nil {
		t.Fatal(err)
	}
	o.Close()
	ro, err := OpenReadOnly(old)
	if err != nil {
		t.Fatal(err)
	}
	if read, rows, err := ro.InHouseReadback(ctx); err != nil || read != nil || rows != nil {
		t.Errorf("v14 read-only: %v %v %v", read, rows, err)
	}
	ro.Close()
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(old))
	defer db.Close()
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != 14 {
		t.Errorf("read-only open changed the version: %d %v", v, err)
	}
}
