package cli

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/v5avail"
	"oxi2ohip/internal/v5extract"
	"oxi2ohip/internal/v5report"
)

// balanceFiles are the V5 inputs of the availability balance (phase 20g2); only Extract is required.
type balanceFiles struct {
	Extract, RoomTypes, RoomStatus, Blocks string
}

func absPath(p string) string {
	if p == "" {
		return ""
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// balance reads the V5 files and the job store (read-only) and explains the comparison.
func balance(ctx context.Context, g *globals, av monitor.AvailabilityInput, res monitor.AvailabilityResult, f balanceFiles) (monitor.Balance, error) {
	in := monitor.BalanceInput{Availability: av}
	settings, err := config.LoadSettings(g.settings)
	if err != nil {
		return monitor.Balance{}, err
	}
	in.KeyColumn = settings.ExtractIDColumn
	if in.Extract, err = v5extract.Load(f.Extract); err != nil {
		return monitor.Balance{}, err
	}
	if f.RoomTypes != "" {
		if in.RoomTypes, err = v5avail.LoadRoomTypes(f.RoomTypes); err != nil {
			return monitor.Balance{}, err
		}
	}
	if f.RoomStatus != "" {
		lines, err := v5report.ReadRoomStatus(f.RoomStatus)
		if err != nil {
			return monitor.Balance{}, err
		}
		in.OutOfOrder = map[string]int{}
		for _, l := range lines {
			if l.Status == "OO" { // out of service does not take a room from availability
				if l.RoomType == "" {
					return monitor.Balance{}, fmt.Errorf("%s: no ROOM_TYPE column: the out of order rooms cannot be counted per room type", f.RoomStatus)
				}
				in.OutOfOrder[l.RoomType]++
			}
		}
	}
	if f.Blocks != "" {
		if in.Blocks, err = readBlockGrids(f.Blocks); err != nil {
			return monitor.Balance{}, err
		}
		blockStatuses(g, in.Blocks, av.UseDefault)
	}
	st, err := openUtilityStore(g.store, false)
	if err != nil {
		return monitor.Balance{}, err
	}
	if st != nil {
		defer st.Close()
		if in.Jobs, err = st.Jobs(ctx, time.Time{}, time.Time{}); err != nil {
			return monitor.Balance{}, err
		}
		if in.Readback, err = st.Readbacks(ctx); err != nil {
			return monitor.Balance{}, err
		}
		if in.Ranges, err = st.ReadbackRanges(ctx); err != nil {
			return monitor.Balance{}, err
		}
	}
	return monitor.ComputeBalance(in, res), nil
}

// readBlockGrids reads the OXI block files directly in dir (other OXI kinds are skipped): each
// block's status and its grid of rooms per V5 room type and night.
func readBlockGrids(dir string) ([]monitor.V5Block, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.xml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := []monitor.V5Block{}
	for _, p := range paths {
		f, err := oxi.ParseFile(p)
		if err != nil {
			return nil, err
		}
		if f.Block == nil {
			continue
		}
		b := monitor.V5Block{Code: f.Block.Code, Status: strings.TrimSpace(f.Block.BookingStatus),
			ReservationType: strings.TrimSpace(f.Block.ReservationType), Grid: map[string]map[string]int{}}
		for _, row := range f.Block.Grid {
			n, err := strconv.Atoi(strings.TrimSpace(row.Rooms))
			if err != nil || row.RoomType == "" || len(row.Date) < 10 {
				continue
			}
			if b.Grid[row.RoomType] == nil {
				b.Grid[row.RoomType] = map[string]int{}
			}
			b.Grid[row.RoomType][row.Date[:10]] = n
		}
		out = append(out, b)
	}
	return out, nil
}

// blockStatuses resolves each V5 block status through BlockStatusMapping (as the block post does)
// and looks up the type OPERA Cloud configures for it in the catalogue snapshot (Load cloud lists
// stores it since phase 20g2). What is not found stays empty: the balance then falls back on the
// status (DEF and ACT deduct).
func blockStatuses(g *globals, blocks []monitor.V5Block, useDefault bool) {
	var cat *catalogue.Catalogue
	if g.catalogue != "" {
		cat, _ = catalogue.Read(g.catalogue)
	}
	var file *mapping.File
	if set, err := mapping.Load(g.mapping); err == nil {
		file = set.File("BlockStatusMapping")
	}
	for i := range blocks {
		b := &blocks[i]
		if b.Status == "" {
			continue
		}
		if file != nil {
			var inCloud func(string) bool
			if cat != nil && cat.KnowsList("BlockStatusMapping") {
				inCloud = cat.InCloud("BlockStatusMapping")
			}
			if res, err := file.Resolve(b.Status, inCloud, useDefault); err == nil {
				b.CloudStatus = res.Code
			}
		}
		if cat != nil {
			code := b.CloudStatus
			if code == "" {
				code = b.Status
			}
			b.StatusType = cat.BlockStatusType(code)
		}
	}
}

// writeBalanceCSV writes the cells with their causes, then the reservations behind them, then
// the V5 check's remainders (codes and dates only, no guest data).
func writeBalanceCSV(path string, b monitor.Balance) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	head := []string{"section", "night", "room_type", "difference"}
	head = append(head, monitor.CauseOrder...)
	head = append(head, "not_explained", "v5_id", "v5_confirmation", "oc_id", "oc_confirmation", "arrival", "departure", "cause")
	w.Write(head)
	blank := func(n int) []string { return make([]string, n) }
	for _, c := range b.Cells {
		row := []string{"cell", c.Night, c.RoomType, strconv.Itoa(c.Diff)}
		for _, cause := range monitor.CauseOrder {
			row = append(row, strconv.Itoa(c.Causes[cause]))
		}
		row = append(row, strconv.Itoa(c.NotExplained))
		w.Write(append(row, blank(7)...))
	}
	for _, r := range b.Reservations {
		row := []string{"reservation", "", r.RoomType, strconv.Itoa(r.Net)}
		row = append(row, blank(len(monitor.CauseOrder)+1)...)
		w.Write(append(row, r.V5ID, r.V5Confirmation, r.OCID, r.OCConfirmation, r.Arrival, r.Departure, r.Cause))
	}
	if b.V5Check != nil {
		for _, r := range b.V5Check.Rows {
			row := []string{"v5check", r.Night, r.RoomType, strconv.Itoa(r.Remainder)}
			w.Write(append(row, blank(len(monitor.CauseOrder)+8)...))
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
