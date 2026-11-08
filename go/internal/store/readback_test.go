package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// TestReadbackMigrationV5: a version 4 store opens at the current version with its jobs kept and an empty
// read-back; read-only, the version 4 store has no read-back and is not changed.
func TestReadbackMigrationV5(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{schema, migrationV2, migrationV3, migrationV4, `PRAGMA user_version = 4`,
		`INSERT INTO jobs (entity, src_id, step, status, dst_id, updated_at) VALUES ('reservation','7900001','create','done','5001','2026-10-01T00:00:00Z')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if rb, err := ro.Readbacks(ctx); err != nil || rb != nil {
		t.Errorf("v4 read-back %v %v", rb, err)
	}
	ro.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.version != schemaVersion {
		t.Errorf("version %d", st.version)
	}
	if id, ok, _ := st.DstID(ctx, EntityReservation, "7900001"); !ok || id != "5001" {
		t.Errorf("job lost: %q %v", id, ok)
	}
	if rb, err := st.Readbacks(ctx); err != nil || len(rb) != 0 {
		t.Errorf("new read-back %v %v", rb, err)
	}
}

// TestReplaceReadbackRange: a Refresh replaces the saved rows of its arrival dates only.
func TestReplaceReadbackRange(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first := []Readback{
		{DstID: "1", Arrival: "2024-10-01", Departure: "2024-10-02", Status: "Reserved"},
		{DstID: "2", Arrival: "2024-10-15", Departure: "2024-10-16", Status: "Reserved"},
		{DstID: "3", Arrival: "2024-11-01", Departure: "2024-11-02", Status: "Reserved"},
	}
	if err := st.ReplaceReadback(ctx, "2024-10-01", "2024-11-30", "r1", first); err != nil {
		t.Fatal(err)
	}
	// October again: 2 is gone from OPERA Cloud, 1 changed room type; 3 (November) stays.
	again := []Readback{{DstID: "1", Arrival: "2024-10-01", Departure: "2024-10-02", RoomType: "DK", Status: "Reserved", Shared: 1}}
	if err := st.ReplaceReadback(ctx, "2024-10-01", "2024-10-31", "r2", again); err != nil {
		t.Fatal(err)
	}
	rb, err := st.Readbacks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rb) != 2 || rb[0].DstID != "1" || rb[0].RoomType != "DK" || rb[0].Shared != 1 || rb[1].DstID != "3" {
		t.Errorf("read-back %+v", rb)
	}
	ranges, err := st.ReadbackRanges(ctx)
	if err != nil || len(ranges) != 2 || ranges[1].Run != "r2" || ranges[1].Count != 1 {
		t.Errorf("ranges %+v %v", ranges, err)
	}
	if !Covered(ranges, "2024-11-30") || Covered(ranges, "2024-12-01") {
		t.Error("Covered")
	}
}
