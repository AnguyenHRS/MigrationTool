// Package legacydb shares migration state with the old tool's data.db, both ways
// (decisions.md 2026-10-24): Import takes the old tool's create outcomes of profiles and
// reservations into the job store, so a record it created is never created again; Export writes
// the store's records into the old tables, so the old tool skips them.
//
// Only the Profile and Reservation tables are touched, and only their ID and status columns, plus
// on export the share columns of Reservation and the CombineShares rows of the reservations
// written (phase 18a).
// RawFile (full XML with card numbers) and HttpRequest (call bodies) are never read or written
// (hard rule 2). Blocks are not shared: the old Allotment table keys them by a number, the store
// by the V5 block code, so the two cannot be matched.
package legacydb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"oxi2ohip/internal/store"
)

// table is one shared old table and the store entity it holds.
type table struct {
	name, entity string
}

var tables = []table{{"Profile", store.EntityProfile}, {"Reservation", store.EntityReservation}}

// columns each old table must have (the ones read or written here).
var columns = map[string][]string{
	"Profile":       {"SrcId", "DstId", "CreateDateTime", "UpdateDateTime", "CreateStatus", "UpdateStatus", "RawFileId"},
	"Reservation":   {"SrcId", "DstId", "DstConfirmationId", "CreateDateTime", "UpdateDateTime", "CreateStatus", "UpdateStatus", "IsShared", "CompleteCombineShare", "HasRateAmountShare", "RawFileId"},
	"Allotment":     {"SrcId"},
	"CombineShares": {"combineKeyId", "CombineSharesKey"},
}

// Counts are what happened to the records of one entity. Fields are in sorted key order.
type Counts struct {
	Conflicts int `json:"conflicts"` // a different cloud ID on each side: nothing changed
	Failed    int `json:"failed"`    // taken over as failed (tried again on the next post)
	Kept      int `json:"kept"`      // the target is further along: nothing changed
	Same      int `json:"same"`      // already the same on both sides
	Skipped   int `json:"skipped"`   // nothing to share (pending, waiting, no ID)
	Taken     int `json:"taken"`     // written to the target
	Unknown   int `json:"unknown"`   // taken over with the outcome not known (the next post reads the cloud first)
}

// Conflict is a record created on both sides with different cloud IDs: someone checks it in
// OPERA Cloud. IDs only.
type Conflict struct {
	Entity  string `json:"entity"`
	OldTool string `json:"oldTool"` // the old tool's cloud ID
	Store   string `json:"store"`   // oxi2ohip's cloud ID
	SrcID   string `json:"srcId"`
}

// Report is the outcome of an import or export. Fields are in sorted key order.
type Report struct {
	Backup       string     `json:"backup,omitempty"` // export: the copy made before writing
	Blocks       int        `json:"blocks"`           // old Allotment rows / store blocks, not shared
	Conflicts    []Conflict `json:"conflicts"`
	Profiles     Counts     `json:"profiles"`
	Reservations Counts     `json:"reservations"`
}

func (r *Report) counts(entity string) *Counts {
	if entity == store.EntityProfile {
		return &r.Profiles
	}
	return &r.Reservations
}

// ErrNotLegacy: the file is not an old-tool data.db.
var ErrNotLegacy = errors.New("not an old-tool data.db")

func open(path string, readOnly bool) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(3000)"
	if readOnly {
		dsn += "&mode=ro"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for name, cols := range columns {
		have := map[string]bool{}
		rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, name)
		if err != nil {
			db.Close()
			return nil, locked(err)
		}
		for rows.Next() {
			var c string
			rows.Scan(&c)
			have[c] = true
		}
		rows.Close()
		for _, c := range cols {
			if !have[c] {
				db.Close()
				return nil, fmt.Errorf("%w: table %s has no column %s", ErrNotLegacy, name, c)
			}
		}
	}
	return db, nil
}

// locked turns SQLite's busy error into the user's next step.
func locked(err error) error {
	if err != nil && (strings.Contains(err.Error(), "SQLITE_BUSY") || strings.Contains(err.Error(), "database is locked")) {
		return fmt.Errorf("the old tool's database is in use: close the old tool first (%v)", err)
	}
	return err
}

// statusOf maps the old tool's CreateStatus to a store status; ok is false for a record with
// nothing to take over.
func statusOf(old string, dst string) (store.Status, bool) {
	switch strings.ToLower(strings.TrimSpace(old)) {
	case "success":
		return store.Done, dst != ""
	case "unknown":
		return store.Inflight, true
	case "failed":
		return store.Failed, true
	}
	return "", false
}

// Import takes the old tool's create outcomes of profiles and reservations into the store. The
// old file is opened read-only.
func Import(ctx context.Context, oldPath string, st *store.Store) (Report, error) {
	rep := Report{Conflicts: []Conflict{}}
	db, err := open(oldPath, true)
	if err != nil {
		return rep, err
	}
	defer db.Close()
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM Allotment`).Scan(&rep.Blocks); err != nil {
		return rep, locked(err)
	}
	for _, t := range tables {
		conf := "NULL"
		if t.entity == store.EntityReservation {
			conf = "DstConfirmationId"
		}
		rows, err := db.QueryContext(ctx, `SELECT SrcId, DstId, CreateStatus, `+conf+` FROM `+t.name+` ORDER BY SrcId`)
		if err != nil {
			return rep, locked(err)
		}
		type rec struct{ src, dst, status, conf string }
		var recs []rec
		for rows.Next() {
			var src, dst, status, c sql.NullString
			if err := rows.Scan(&src, &dst, &status, &c); err != nil {
				rows.Close()
				return rep, err
			}
			recs = append(recs, rec{src.String, dst.String, status.String, c.String})
		}
		rows.Close()
		n := rep.counts(t.entity)
		for _, r := range recs {
			status, ok := statusOf(r.status, r.dst)
			if !ok || r.src == "" {
				n.Skipped++
				continue
			}
			dst, conf := r.dst, r.conf
			if status != store.Done {
				dst, conf = "", ""
			}
			out, err := st.ImportCreate(ctx, t.entity, r.src, status, dst, conf, "failed in the old tool")
			if err != nil {
				return rep, err
			}
			switch out {
			case store.ImportSame:
				n.Same++
			case store.ImportKept:
				n.Kept++
			case store.ImportConflict:
				n.Conflicts++
				here, _, _ := st.DstID(ctx, t.entity, r.src)
				rep.Conflicts = append(rep.Conflicts, Conflict{Entity: t.entity, SrcID: r.src, OldTool: r.dst, Store: here})
			default:
				switch status {
				case store.Done:
					n.Taken++
				case store.Inflight:
					n.Unknown++
				default:
					n.Failed++
				}
			}
		}
	}
	return rep, nil
}

// Export writes the store's profiles and reservations into the old tables, after copying the
// old file to <file>.bak-<time> next to it. A record the old file lacks is added; an old row that
// is not Success is updated; an old Success row is never changed (a different ID is a conflict).
// Pending and waiting records are oxi2ohip's own and are not written.
func Export(ctx context.Context, st *store.Store, oldPath string) (Report, error) {
	rep := Report{Conflicts: []Conflict{}}
	if _, err := os.Stat(oldPath + "-wal"); err == nil {
		return rep, errors.New("the old tool's database has an open write-ahead log: close the old tool first")
	}
	db, err := open(oldPath, false)
	if err != nil {
		return rep, err
	}
	defer db.Close()
	rows := map[string][]store.LegacyRow{}
	for _, t := range tables {
		if rows[t.entity], err = st.LegacyRows(ctx, t.entity); err != nil {
			return rep, err
		}
	}
	rep.Blocks, _ = st.CreateCount(ctx, store.EntityBlock)

	backup := fmt.Sprintf("%s.bak-%s", oldPath, time.Now().Format("20060102-150405"))
	if err := copyFile(oldPath, backup); err != nil {
		return rep, fmt.Errorf("backup of the old tool's database: %w", err)
	}
	rep.Backup = backup

	conn, err := db.Conn(ctx)
	if err != nil {
		return rep, err
	}
	defer conn.Close()
	// BEGIN IMMEDIATE takes the write lock now: a running old tool fails here, before any change.
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return rep, locked(err)
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	for _, t := range tables {
		n := rep.counts(t.entity)
		for _, r := range rows[t.entity] {
			if err := exportRow(ctx, conn, t, r, n, &rep); err != nil {
				return rep, locked(err)
			}
		}
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return rep, locked(err)
	}
	committed = true
	return rep, nil
}

func exportRow(ctx context.Context, conn *sql.Conn, t table, r store.LegacyRow, n *Counts, rep *Report) error {
	src, err := strconv.ParseInt(r.SrcID, 10, 64)
	if err != nil || (r.CreateStatus != "Success" && r.CreateStatus != "Failed" && r.CreateStatus != "Unknown") {
		n.Skipped++ // the old tables key on numbers; pending and waiting are oxi2ohip's own
		return nil
	}
	var dst any // NULL unless done
	if r.CreateStatus == "Success" {
		d, err := strconv.ParseInt(r.DstID, 10, 64)
		if err != nil {
			n.Skipped++
			return nil
		}
		dst = d
	}
	var oldStatus, oldDst, oldShare sql.NullString
	share := "NULL"
	if t.entity == store.EntityReservation {
		share = `printf('%d%d%d', IFNULL(IsShared, 0), IFNULL(CompleteCombineShare, 0), IFNULL(HasRateAmountShare, 0))`
	}
	err = conn.QueryRowContext(ctx, `SELECT CreateStatus, CAST(DstId AS TEXT), `+share+` FROM `+t.name+` WHERE SrcId = ?`, src).Scan(&oldStatus, &oldDst, &oldShare)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if exists && strings.EqualFold(oldStatus.String, "Success") {
		switch {
		case r.CreateStatus == "Success" && oldDst.String != r.DstID:
			n.Conflicts++
			rep.Conflicts = append(rep.Conflicts, Conflict{Entity: t.entity, SrcID: r.SrcID, OldTool: oldDst.String, Store: r.DstID})
		case r.CreateStatus == "Success":
			n.Same++
		default:
			n.Kept++ // the old tool created it; oxi2ohip's failed or unknown try changes nothing
		}
		return nil
	}
	if exists && strings.EqualFold(oldStatus.String, r.CreateStatus) && (dst == nil || oldDst.String == r.DstID) &&
		(t.entity != store.EntityReservation || oldShare.String == shareKey(r)) {
		n.Same++
		return combineShares(ctx, conn, t, src, r)
	}
	created, updated := oldTime(r.CreateDateTime), oldTime(r.UpdateDateTime)
	update := nullIfEmpty(r.UpdateStatus)
	if t.entity == store.EntityReservation {
		conf := any(nil)
		if c, err := strconv.ParseInt(r.DstConfirmationID, 10, 64); err == nil {
			conf = c
		}
		if exists {
			_, err = conn.ExecContext(ctx, `UPDATE Reservation SET DstId = ?, DstConfirmationId = ?, UpdateDateTime = ?, CreateStatus = ?, UpdateStatus = ?, IsShared = ?, CompleteCombineShare = ?, HasRateAmountShare = ? WHERE SrcId = ?`,
				dst, conf, updated, r.CreateStatus, update, oneOrNull(r.IsShared), oneOrNull(r.CompleteCombineShare), oneOrNull(r.HasRateAmountShare), src)
		} else {
			_, err = conn.ExecContext(ctx, `INSERT INTO Reservation (SrcId, DstId, DstConfirmationId, CreateDateTime, UpdateDateTime, CreateStatus, UpdateStatus, IsShared, CompleteCombineShare, HasRateAmountShare, RawFileId) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
				src, dst, conf, created, updated, r.CreateStatus, update, oneOrNull(r.IsShared), oneOrNull(r.CompleteCombineShare), oneOrNull(r.HasRateAmountShare))
		}
		if err == nil {
			err = combineShares(ctx, conn, t, src, r)
		}
	} else if exists {
		_, err = conn.ExecContext(ctx, `UPDATE Profile SET DstId = ?, UpdateDateTime = ?, CreateStatus = ?, UpdateStatus = ? WHERE SrcId = ?`,
			dst, updated, r.CreateStatus, update, src)
	} else {
		_, err = conn.ExecContext(ctx, `INSERT INTO Profile (SrcId, DstId, CreateDateTime, UpdateDateTime, CreateStatus, UpdateStatus, RawFileId) VALUES (?, ?, ?, ?, ?, ?, NULL)`,
			src, dst, created, updated, r.CreateStatus, update)
	}
	if err != nil {
		return err
	}
	n.Taken++
	return nil
}

// oldTime writes a store time (RFC 3339) as the old tool does: local "2006-01-02 15:04:05.000".
func oldTime(t string) any {
	p, err := time.Parse(time.RFC3339Nano, t)
	if err != nil {
		return nil
	}
	return p.Local().Format("2006-01-02 15:04:05.000")
}

// oneOrNull writes a share flag as the old tool does: 1, or NULL (never 0).
func oneOrNull(b bool) any {
	if b {
		return 1
	}
	return nil
}

// shareKey is the share flags of a row as the old-row query above prints them.
func shareKey(r store.LegacyRow) string {
	k := ""
	for _, b := range []bool{r.IsShared, r.CompleteCombineShare, r.HasRateAmountShare} {
		if b {
			k += "1"
		} else {
			k += "0"
		}
	}
	return k
}

// combineShares replaces the CombineShares rows of a reservation written to the old table with
// one row per V5 share partner, as the old tool records them (combineKeyId = the leg,
// CombineSharesKey = a partner, also one not in the export).
func combineShares(ctx context.Context, conn *sql.Conn, t table, src int64, r store.LegacyRow) error {
	if t.entity != store.EntityReservation {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM CombineShares WHERE combineKeyId = ?`, src); err != nil {
		return err
	}
	for _, p := range r.SharePartners {
		key, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			continue // the old table keys on numbers
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO CombineShares (combineKeyId, CombineSharesKey) VALUES (?, ?)`, src, key); err != nil {
			return err
		}
	}
	return nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
