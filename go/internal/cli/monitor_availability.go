package cli

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5avail"
)

// availabilityOutput is the command's JSON: the comparison plus where it was written.
type availabilityOutput struct {
	monitor.AvailabilityResult
	Report  string           `json:"report"`
	Out     string           `json:"out"`
	Run     string           `json:"run,omitempty"` // the Refresh's run in the job store (its HttpRequest rows)
	Balance *monitor.Balance `json:"balance,omitempty"`
	Inputs  *balanceInputs   `json:"inputs,omitempty"` // the balance's V5 files (phase 20g2)
}

// balanceInputs are the balance's V5 files, absolute paths; empty when not given. Apart from the
// comparison's fields, whose "roomTypes" is the list of cloud room types.
type balanceInputs struct {
	Extract    string `json:"extract"`
	RoomTypes  string `json:"roomTypes,omitempty"`
	RoomStatus string `json:"roomStatus,omitempty"`
	Blocks     string `json:"blocks,omitempty"`
}

// availabilityToday is the business date used before any Refresh (a test sets it).
var availabilityToday = monitor.Today

// runMonitorAvailability handles `monitor availability` (phase 20g1): the V5 availability
// report against OPERA Cloud's AvailableRooms per cloud room type and night, from the saved
// read-back. Offline unless --refresh: then the business date and getInventoryStatistics are
// read through a read-only client (GETs only) and saved first. It never posts. With the V5
// future reservations extract (phase 20g2) it also explains each difference (the balance);
// --room-types, --room-status and --blocks add the hotel-level causes and the V5 check.
func runMonitorAvailability(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "monitor:", err)
		return exitError
	}
	fs := newFlagSet("monitor availability", g, stderr)
	refresh := fs.Bool("refresh", false, "read OPERA Cloud availability first (GETs only) and save it")
	from := fs.String("from", "", "first night to compare (YYYY-MM-DD)")
	to := fs.String("to", "", "last night to compare (YYYY-MM-DD)")
	roomTypes := fs.String("room-types", "", "the V5 Room Type report (Room_type.txt): rooms per room type")
	roomStatus := fs.String("room-status", "", "the V5 Room Status report (Room_Status.txt): out of order rooms")
	blocks := fs.String("blocks", "", "a folder of V5 OXI block files: the block grids")
	var pos []string // the report and the extract; flags may come before, between or after them
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return exitError
		}
		if fs.NArg() == 0 {
			break
		}
		pos, rest = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
	if len(pos) < 1 || len(pos) > 2 {
		fmt.Fprintln(stderr, monitorUsage)
		return exitError
	}
	if len(pos) == 1 && (*roomTypes != "" || *roomStatus != "" || *blocks != "") {
		return fail(errors.New("--room-types, --room-status and --blocks need the V5 future reservations extract"))
	}
	for _, d := range []string{*from, *to} {
		if _, err := time.Parse(time.DateOnly, d); d != "" && err != nil {
			return fail(fmt.Errorf("date %q: use YYYY-MM-DD", d))
		}
	}
	if *from != "" && *to != "" && *from > *to {
		return fail(fmt.Errorf("--from %s is after --to %s", *from, *to))
	}
	rep, err := v5avail.Load(pos[0])
	if err != nil {
		return fail(err)
	}
	in := monitor.AvailabilityInput{Report: rep, From: *from, To: *to, Today: availabilityToday()}
	settings, err := config.LoadSettings(g.settings)
	if err != nil {
		return fail(err)
	}
	in.UseDefault = settings.UseDefaultMappingValue
	if set, err := mapping.Load(g.mapping); err == nil {
		in.RoomTypes = set.File("RoomTypesMapping")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	if g.catalogue != "" { // the saved cloud room types, for the mapping's same-code rule
		if cat, err := catalogue.Read(g.catalogue); err == nil && cat.KnowsList("RoomTypesMapping") {
			in.InCloud = cat.InCloud("RoomTypesMapping")
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	var run string
	if *refresh {
		if run, err = refreshAvailability(ctx, g, rep, *from, *to, stderr); err != nil {
			return fail(err)
		}
	}
	st, err := openUtilityStore(g.store, false) // read-only; nil when there is no store yet
	if err != nil {
		return fail(err)
	}
	if st != nil {
		in.Cloud, err = st.CloudAvailabilities(ctx)
		if err == nil {
			in.Ranges, err = st.AvailabilityRanges(ctx)
		}
		st.Close()
		if err != nil {
			return fail(err)
		}
	}
	res := monitor.CompareAvailability(in)
	var bal *monitor.Balance
	var bin balanceFiles
	if len(pos) == 2 {
		bin = balanceFiles{Extract: pos[1], RoomTypes: *roomTypes, RoomStatus: *roomStatus, Blocks: *blocks}
		b, err := balance(ctx, g, in, res, bin)
		if err != nil {
			return fail(err)
		}
		bal = &b
	}
	dir, _, err := orchestrator.NewRunFolder(filepath.Dir(g.store), time.Now())
	if err != nil {
		return fail(err)
	}
	abs, err := filepath.Abs(pos[0])
	if err != nil {
		abs = pos[0]
	}
	out := availabilityOutput{AvailabilityResult: res, Report: abs, Out: dir, Run: run, Balance: bal}
	if bal != nil {
		out.Inputs = &balanceInputs{Extract: absPath(bin.Extract), RoomTypes: absPath(bin.RoomTypes), RoomStatus: absPath(bin.RoomStatus), Blocks: absPath(bin.Blocks)}
	}
	if err := writeFileJSON(filepath.Join(dir, "availability.json"), out); err != nil {
		return fail(err)
	}
	if err := writeAvailabilityCSV(filepath.Join(dir, "availability.csv"), res); err != nil {
		return fail(err)
	}
	if bal != nil {
		if err := writeBalanceCSV(filepath.Join(dir, "balance.csv"), *bal); err != nil {
			return fail(err)
		}
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	if res.NeedsAttention() || (bal != nil && (bal.NotExplained > 0 || (bal.V5Check != nil && bal.V5Check.Remainder > 0))) {
		return exitProblems
	}
	return exitOK
}

// refreshAvailability reads the hotel's business date, then AvailableRooms per room type for
// the report's nights from the business date on (inside --from/--to), and saves them. The
// client refuses anything but a GET; the calls are logged as a run of the job store.
func refreshAvailability(ctx context.Context, g *globals, rep *v5avail.Report, from, to string, stderr io.Writer) (string, error) {
	calls := &callLog{stderr: stderr}
	client, err := connectWith(g, true, calls.record, stderr)
	if err != nil {
		return "", err
	}
	st, err := store.Open(g.store) // the read-back is written: a post running now holds the lock
	if err != nil {
		return "", err
	}
	defer st.Close()
	_, run, err := orchestrator.NewRunFolder(filepath.Dir(g.store), time.Now())
	if err != nil {
		return "", err
	}
	calls.start(st, run)
	if err := st.StartRun(ctx, run, "monitor availability"); err != nil {
		return "", err
	}
	finish := func(err error) (string, error) {
		st.FinishRun(ctx, run, fmt.Sprintf(`{"error":%q}`, err.Error()))
		return "", err
	}
	bd, err := client.GetBusinessDate(ctx)
	if err != nil {
		return finish(err)
	}
	first, last := maxDate(rep.First, bd, from), rep.Last
	if to != "" && to < last {
		last = to
	}
	if first > last {
		return finish(fmt.Errorf("no night of the report (%s to %s) is on or after the business date %s inside the dates asked", rep.First, rep.Last, bd))
	}
	start, err := time.Parse(time.DateOnly, first)
	if err != nil {
		return finish(err)
	}
	end, err := time.Parse(time.DateOnly, last)
	if err != nil {
		return finish(err)
	}
	avail, err := client.GetAvailability(ctx, start, end)
	if err != nil {
		return finish(err)
	}
	var rows []store.CloudAvailability
	for rt, nights := range avail.RoomTypes {
		for night, n := range nights {
			row := store.CloudAvailability{Night: night, RoomType: rt, Available: n}
			if d, ok := avail.Details[rt][night]; ok {
				row.Detail, row.Physical, row.OutOfOrder, row.Overbooking, row.BlockNPU = true, d.Physical, d.OutOfOrder, d.Overbooking, d.BlockNPU
			}
			rows = append(rows, row)
		}
	}
	if err := st.ReplaceAvailability(ctx, first, last, run, bd, rows); err != nil {
		return finish(err)
	}
	st.FinishRun(ctx, run, fmt.Sprintf(`{"businessDate":%q,"from":%q,"read":%d,"to":%q}`, bd, first, len(rows), last))
	return run, nil
}

// maxDate is the latest of the non-empty YYYY-MM-DD dates.
func maxDate(ds ...string) string {
	sort.Strings(ds)
	return ds[len(ds)-1]
}

// writeAvailabilityCSV writes every difference, then the V5 room types without a cloud type.
func writeAvailabilityCSV(path string, r monitor.AvailabilityResult) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	w.Write([]string{"night", "room_type", "v5_room_types", "v5", "opera_cloud", "difference", "problem"})
	for _, d := range r.Differences {
		w.Write([]string{d.Night, d.RoomType, d.V5Types, strconv.Itoa(d.V5), strconv.Itoa(d.OC), strconv.Itoa(d.Diff), ""})
	}
	for _, u := range r.Unmapped {
		w.Write([]string{"", "", u.V5Type, strconv.Itoa(u.RoomNights), "", "", u.Problem})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
