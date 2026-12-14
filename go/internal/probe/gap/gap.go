// Package gap compares the newest OXI message of every V5 record in probe.db with the latest
// Oracle extract and lists the differences. The gaps become the resync list: From–To ranges of
// confirmation numbers for the OXI Resync form (run by hand or with DataLoad) and a list of
// block codes. It only reads probe.db and writes its own tables and CSV files; it never talks to
// V5 or OPERA Cloud.
package gap

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/probe/store"
	"oxi2ohip/internal/transform"
)

// Gap kinds.
const (
	MissingInOXI = "missing_in_oxi" // in the database, no OXI message: resync it
	Differs      = "differs"        // a field differs: the message is older than the database, resync it
	NotInExtract = "not_in_extract" // OXI message, not in the extract: usually cancelled, past or outside the window
	GridDiffers  = "grid_differs"   // block grid night differs (only with Options.Grid)
	CountDiffers = "count_differs"  // active blocks in V5 (the hotel's count query) differ from the OXI block records
)

// Gap is one difference.
type Gap struct {
	Kind     string // reservation or block
	V5ID     string // CONFIRMATION_NO, or block code
	Gap      string
	Field    string
	XMLValue string
	DBValue  string
	Reason   string
	Start    string // arrival or block start, for the resync list
}

// Options of a check.
type Options struct {
	OutDir   string
	MergeGap int  // missing numbers at most this far apart share one From–To range
	Grid     bool // compare the block grid per night [Guess: field pairing, see gridPairs]
}

// Report of one check.
type Report struct {
	CheckID      int64
	BusinessDate string
	Runs         []store.ExtractRun
	Gaps         []Gap
	Ranges       [][2]string // From, To
	Blocks       []Gap       // blocks to resync
	Files        []string
	// Active blocks: the hotel's count in V5 (blockcount extract) and the OXI block records
	// still running on the business date; -1 when there is no blockcount extract.
	BlockCountV5, BlockCountOXI int
}

// statusPairs pairs the OXI RoomStay reservationStatusType with the V5 RESV_STATUS values it
// can stand for. [Guess] not proven on a V5 record yet; a status outside this table is not
// compared.
var statusPairs = map[string][]string{
	"RESERVED": {"RESERVED"},
	"INHOUSE":  {"CHECKED IN", "DUE OUT"},
	"CANCELED": {"CANCELLED", "CANCELED"},
}

// Check runs the comparison and writes the files.
func Check(ctx context.Context, db *store.DB, o Options) (Report, error) {
	rep := Report{BlockCountV5: -1, BlockCountOXI: -1}
	runs := map[string]store.ExtractRun{}
	for _, k := range []string{"future", "inhouse", "block", "blockcount"} {
		r, err := db.LastGoodExtract(ctx, k)
		if err != nil {
			return rep, err
		}
		if r.ID != 0 {
			runs[k] = r
			rep.Runs = append(rep.Runs, r)
			if r.BusinessDate > rep.BusinessDate {
				rep.BusinessDate = r.BusinessDate
			}
		}
	}
	if len(runs) == 0 {
		return rep, errors.New("no finished Oracle extract in probe.db: run probe extract first")
	}
	oxiRes, err := latest(ctx, db, "reservation")
	if err != nil {
		return rep, err
	}
	if runs["future"].ID != 0 || runs["inhouse"].ID != 0 {
		dbRes, err := extractReservations(ctx, db, runs["future"].ID, runs["inhouse"].ID)
		if err != nil {
			return rep, err
		}
		rep.Gaps = append(rep.Gaps, compareReservations(dbRes, oxiRes, runs["future"].ID != 0 && runs["inhouse"].ID != 0, rep.BusinessDate)...)
	}
	if b := runs["block"]; b.ID != 0 {
		gs, err := compareBlocks(ctx, db, b.ID, rep.BusinessDate, o.Grid)
		if err != nil {
			return rep, err
		}
		rep.Gaps = append(rep.Gaps, gs...)
	}
	if bc := runs["blockcount"]; bc.ID != 0 {
		n, err := activeOXIBlocks(ctx, db, bc.BusinessDate)
		if err != nil {
			return rep, err
		}
		rep.BlockCountV5, rep.BlockCountOXI = bc.Rows, n
		if n != bc.Rows {
			rep.Gaps = append(rep.Gaps, Gap{Kind: "block", V5ID: "*", Gap: CountDiffers, Field: "active blocks",
				XMLValue: strconv.Itoa(n), DBValue: strconv.Itoa(bc.Rows),
				Reason: "active blocks in V5 (allotment count) differ from the OXI block records ending on or after the business date; the block grid gaps name the missing ones [Guess: OXI status CANCEL = the excluded V5 statuses]"})
		}
	}
	sort.SliceStable(rep.Gaps, func(i, j int) bool {
		a, b := rep.Gaps[i], rep.Gaps[j]
		if a.Kind != b.Kind {
			return a.Kind > b.Kind // reservations first
		}
		if a.V5ID != b.V5ID {
			return lessID(a.V5ID, b.V5ID)
		}
		return a.Field < b.Field
	})
	rep.Ranges, rep.Blocks = resyncList(rep.Gaps, o.MergeGap)
	if rep.CheckID, err = save(ctx, db, rep); err != nil {
		return rep, err
	}
	if o.OutDir != "" {
		if rep.Files, err = writeFiles(o.OutDir, rep); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

type record struct {
	Status, Arrival, Departure, RoomType, RateCode, BlockCode string
	MessageID                                                 int64
}

func latest(ctx context.Context, db *store.DB, kind string) (map[string]record, error) {
	rows, err := db.QueryContext(ctx, `SELECT v5_id, status, arrival, departure, room_type, rate_code, block_code, message_id
		FROM oxi_latest WHERE kind = ?`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]record{}
	for rows.Next() {
		var id string
		var r record
		if err := rows.Scan(&id, &r.Status, &r.Arrival, &r.Departure, &r.RoomType, &r.RateCode, &r.BlockCode, &r.MessageID); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// extractReservations reads both reservation extracts; a reservation in both is taken from the
// in-house one (newer state).
func extractReservations(ctx context.Context, db *store.DB, future, inhouse int64) (map[string]record, error) {
	out := map[string]record{}
	for _, run := range []int64{future, inhouse} {
		if run == 0 {
			continue
		}
		rows, err := db.QueryContext(ctx, `SELECT confirmation_no, resv_status, arrival, departure, room_type, rate_code, block_code
			FROM extract_reservation WHERE run_id = ?`, run)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var r record
			if err := rows.Scan(&id, &r.Status, &r.Arrival, &r.Departure, &r.RoomType, &r.RateCode, &r.BlockCode); err != nil {
				rows.Close()
				return nil, err
			}
			if id != "" {
				out[id] = r
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func compareReservations(dbRes, oxiRes map[string]record, bothExtracts bool, bdate string) []Gap {
	var out []Gap
	for id, d := range dbRes {
		x, ok := oxiRes[id]
		if !ok {
			out = append(out, Gap{Kind: "reservation", V5ID: id, Gap: MissingInOXI, Start: d.Arrival,
				DBValue: d.Status, Reason: "in the database, no OXI message yet: resync it"})
			continue
		}
		add := func(field, xv, dv, reason string) {
			out = append(out, Gap{Kind: "reservation", V5ID: id, Gap: Differs, Field: field, XMLValue: xv, DBValue: dv,
				Start: d.Arrival, Reason: reason})
		}
		const older = "the OXI message is older than the database: wait for the next event or resync it"
		if x.Arrival != d.Arrival {
			add("arrival", x.Arrival, d.Arrival, older)
		}
		if x.Departure != d.Departure {
			add("departure", x.Departure, d.Departure, older)
		}
		if !strings.EqualFold(x.RoomType, d.RoomType) {
			add("room_type", x.RoomType, d.RoomType, older)
		}
		// An embedded sharer carries rate SHARE in its message (the tool's own split, phase
		// 18f); its database rate is not comparable.
		if !transform.IsShareRate(x.RateCode) && !strings.EqualFold(x.RateCode, d.RateCode) {
			add("rate_code", x.RateCode, d.RateCode, older)
		}
		if !strings.EqualFold(x.BlockCode, d.BlockCode) {
			add("block_code", x.BlockCode, d.BlockCode, older)
		}
		if want, known := statusPairs[x.Status]; known && d.Status != "" && !contains(want, d.Status) {
			add("status", x.Status, d.Status, older+" [Guess: status pairing not proven]")
		}
	}
	if bothExtracts {
		for id, x := range oxiRes {
			if _, ok := dbRes[id]; ok || x.Status == "CANCELED" {
				continue
			}
			if x.Status == "INHOUSE" || (x.Departure != "" && x.Departure > bdate) {
				out = append(out, Gap{Kind: "reservation", V5ID: id, Gap: NotInExtract, XMLValue: x.Status, Start: x.Arrival,
					Reason: "OXI message, not in the extract: cancelled, checked out, moved or outside the query window; usually fine"})
			}
		}
	}
	return out
}

// gridPairs pairs block grid fields: database column, OXI element. [Guess] TO_SELL ↔
// numberToBlock and SOLD ↔ mfNumberSold are not proven on a V5 block yet, so the grid
// comparison is off unless asked for.
var gridPairs = [][2]string{{"to_sell", "numberToBlock"}, {"sold", "mfNumberSold"}}

func compareBlocks(ctx context.Context, db *store.DB, runID int64, bdate string, grid bool) ([]Gap, error) {
	type night struct{ toSell, sold string }
	codes := map[string]string{} // code → first night
	nights := map[string]map[string]night{}
	rows, err := db.QueryContext(ctx, `SELECT allotment_code, room_category, allotment_date, to_sell, sold
		FROM extract_block_night WHERE run_id = ?`, runID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var code, room, day, toSell, sold string
		if err := rows.Scan(&code, &room, &day, &toSell, &sold); err != nil {
			rows.Close()
			return nil, err
		}
		if code == "" {
			continue
		}
		if first, ok := codes[code]; !ok || (day != "" && day < first) {
			codes[code] = day
		}
		if nights[code] == nil {
			nights[code] = map[string]night{}
		}
		nights[code][room+"|"+day] = night{toSell, sold}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	oxiBlocks, err := latest(ctx, db, "block")
	if err != nil {
		return nil, err
	}
	var out []Gap
	for code, first := range codes {
		x, ok := oxiBlocks[code]
		if !ok {
			out = append(out, Gap{Kind: "block", V5ID: code, Gap: MissingInOXI, Start: first,
				Reason: "in the database block grid, no OXI block message: resync the block with pickup counts"})
			continue
		}
		if !grid {
			continue
		}
		b, err := blockMessage(ctx, db, x.MessageID)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, g := range b.Grid {
			day := g.Date
			if len(day) > 10 {
				day = day[:10]
			}
			if day < bdate {
				continue
			}
			key := strings.TrimSpace(g.RoomType) + "|" + day
			seen[key] = true
			n, ok := nights[code][key]
			xv := map[string]string{"numberToBlock": num(g.Rooms), "mfNumberSold": num(g.Sold)}
			if !ok {
				out = append(out, Gap{Kind: "block", V5ID: code, Gap: GridDiffers, Field: key, XMLValue: xv["numberToBlock"],
					Start: first, Reason: "night in the OXI block message, not in the database grid [Guess: field pairing]"})
				continue
			}
			dv := map[string]string{"to_sell": num(n.toSell), "sold": num(n.sold)}
			for _, p := range gridPairs {
				if xv[p[1]] != dv[p[0]] {
					out = append(out, Gap{Kind: "block", V5ID: code, Gap: GridDiffers, Field: key + " " + p[0],
						XMLValue: xv[p[1]], DBValue: dv[p[0]], Start: first,
						Reason: "block message out of date: resync the block with pickup counts [Guess: " + p[0] + " = " + p[1] + "]"})
				}
			}
		}
		for key, n := range nights[code] {
			if !seen[key] && strings.SplitN(key, "|", 2)[1] >= bdate && num(n.toSell) != "0" {
				out = append(out, Gap{Kind: "block", V5ID: code, Gap: GridDiffers, Field: key, DBValue: num(n.toSell), Start: first,
					Reason: "night in the database grid, not in the OXI block message [Guess: field pairing]"})
			}
		}
	}
	return out, nil
}

// activeOXIBlocks counts the OXI block records not cancelled whose last night is on or after
// the business date (the block's departure is after it).
func activeOXIBlocks(ctx context.Context, db *store.DB, bdate string) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM oxi_latest WHERE kind = 'block' AND status <> 'CANCEL'
		AND (departure = '' OR departure > ?)`, bdate).Scan(&n)
	return n, err
}

func blockMessage(ctx context.Context, db *store.DB, id int64) (*oxi.Block, error) {
	var body []byte
	if err := db.QueryRowContext(ctx, `SELECT xml_masked FROM oxi_message WHERE id = ?`, id).Scan(&body); err != nil {
		return nil, err
	}
	f, err := oxi.ParseBytes(body)
	if err != nil {
		return nil, fmt.Errorf("message %d: %w", id, err)
	}
	if f.Block == nil {
		return nil, fmt.Errorf("message %d is not a block", id)
	}
	return f.Block, nil
}

// num normalises a count ("10.0", " 10" → "10"; "" → "0").
func num(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "0"
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return s
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func lessID(a, b string) bool {
	x, errA := strconv.ParseInt(a, 10, 64)
	y, errB := strconv.ParseInt(b, 10, 64)
	if errA == nil && errB == nil {
		return x < y
	}
	return a < b
}

// resyncList turns the reservation gaps that need a resync into From–To ranges (numbers at most
// mergeGap apart share a range: resending a few extra reservations is harmless, as the newest
// message wins) and lists the blocks to resync.
func resyncList(gaps []Gap, mergeGap int) ([][2]string, []Gap) {
	numSet := map[int64]bool{}
	var other []string
	blockSeen := map[string]bool{}
	var blocks []Gap
	for _, g := range gaps {
		if g.Gap == NotInExtract || g.Gap == CountDiffers {
			continue
		}
		if g.Kind == "block" {
			if !blockSeen[g.V5ID] {
				blockSeen[g.V5ID] = true
				blocks = append(blocks, g)
			}
			continue
		}
		if n, err := strconv.ParseInt(g.V5ID, 10, 64); err == nil {
			numSet[n] = true
		} else if !contains(other, g.V5ID) {
			other = append(other, g.V5ID)
		}
	}
	nums := make([]int64, 0, len(numSet))
	for n := range numSet {
		nums = append(nums, n)
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	var ranges [][2]string
	for i := 0; i < len(nums); {
		j := i
		for j+1 < len(nums) && nums[j+1]-nums[j] <= int64(mergeGap)+1 {
			j++
		}
		ranges = append(ranges, [2]string{strconv.FormatInt(nums[i], 10), strconv.FormatInt(nums[j], 10)})
		i = j + 1
	}
	sort.Strings(other)
	for _, id := range other {
		ranges = append(ranges, [2]string{id, id})
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].V5ID < blocks[j].V5ID })
	return ranges, blocks
}

func save(ctx context.Context, db *store.DB, rep Report) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var ids []string
	for _, r := range rep.Runs {
		ids = append(ids, r.Kind+":"+strconv.FormatInt(r.ID, 10))
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO check_run (at, business_date, runs, gaps) VALUES (?, ?, ?, ?)`,
		store.Now(), rep.BusinessDate, strings.Join(ids, ","), len(rep.Gaps))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, g := range rep.Gaps {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_gap (check_id, kind, v5_id, gap, field, xml_value, db_value, reason)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, g.Kind, g.V5ID, g.Gap, g.Field, g.XMLValue, g.DBValue, g.Reason); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

// writeFiles writes gaps.csv, resync_reservations.csv (FROM,TO) and resync_blocks.csv
// (BLOCK_CODE,START_DATE). [Guess] the DataLoad sheet's layout is not known yet; these plain
// files are to be matched to it once the team's sheet is seen.
func writeFiles(dir string, rep Report) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	gaps := [][]string{{"KIND", "V5_ID", "GAP", "FIELD", "XML_VALUE", "DB_VALUE", "START", "REASON"}}
	for _, g := range rep.Gaps {
		gaps = append(gaps, []string{g.Kind, g.V5ID, g.Gap, g.Field, g.XMLValue, g.DBValue, g.Start, g.Reason})
	}
	ranges := [][]string{{"FROM", "TO"}}
	for _, r := range rep.Ranges {
		ranges = append(ranges, []string{r[0], r[1]})
	}
	blocks := [][]string{{"BLOCK_CODE", "START_DATE"}}
	for _, b := range rep.Blocks {
		blocks = append(blocks, []string{b.V5ID, b.Start})
	}
	var files []string
	for name, rows := range map[string][][]string{"gaps.csv": gaps, "resync_reservations.csv": ranges, "resync_blocks.csv": blocks} {
		path := filepath.Join(dir, name)
		if err := writeCSV(path, rows); err != nil {
			return nil, err
		}
		files = append(files, path)
	}
	sort.Strings(files)
	return files, nil
}

func writeCSV(path string, rows [][]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	err = w.WriteAll(rows)
	return errors.Join(err, f.Close())
}
