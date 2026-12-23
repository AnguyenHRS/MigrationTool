package cli

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

const monitorInHouseUsage = "usage: oxi2ohip monitor inhouse <in-house extract.csv|.xlsx> [--refresh]\n" +
	"       oxi2ohip monitor inhouse --refresh   (read OPERA Cloud's in-house list only)"

// inHouseOutput is the command's JSON: in-house tracking plus where it was written.
type inHouseOutput struct {
	monitor.InHouse
	Extract string `json:"extract"`
	Out     string `json:"out"`
	Run     string `json:"run,omitempty"` // the Refresh's run in the job store
}

// runMonitorInHouse handles `monitor inhouse` (phase 37j): the V5 in-house extract
// (RESV_STATUS CHECKED IN) compared with the job store and the saved in-house read-back.
// Offline unless --refresh: then OPERA Cloud's in-house list and business date are read through
// a read-only client (GETs only) and saved first. Without an extract --refresh only reads and
// saves (phase 62g: a hotel with no guests in house has no extract to give). It never posts.
func runMonitorInHouse(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "monitor:", err)
		return exitError
	}
	fs := newFlagSet("monitor inhouse", g, stderr)
	refresh := fs.Bool("refresh", false, "read OPERA Cloud's in-house reservations first (GETs only) and save them")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	pos := fs.Args()
	if len(pos) >= 1 { // flags may also follow the extract
		if err := fs.Parse(pos[1:]); err != nil {
			return exitError
		}
		pos = pos[:1]
	}
	if len(pos) == 0 && *refresh {
		return readInHouseOnly(ctx, g, stdout, stderr)
	}
	if len(pos) != 1 || fs.NArg() != 0 {
		fmt.Fprintln(stderr, monitorInHouseUsage)
		return exitError
	}
	ext, err := v5extract.Load(pos[0])
	if err != nil {
		return fail(err)
	}
	in := monitor.InHouseInput{Extract: ext}
	settings, err := config.LoadSettings(g.settings)
	if err != nil {
		return fail(err)
	}
	in.UseDefault = settings.UseDefaultMappingValue
	in.KeyColumn = settings.ExtractIDColumn
	if settings.DueOutRatePlanCode != nil {
		in.DueOutRate = *settings.DueOutRatePlanCode
	}
	if set, err := mapping.Load(g.mapping); err == nil {
		in.Rooms, in.RoomTypes, in.Rates = set.File("RoomsMapping"), set.File("RoomTypesMapping"), set.File("RatePlanMapping")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	var run string
	if *refresh {
		if run, err = refreshInHouse(ctx, g, stderr); err != nil {
			return fail(err)
		}
	}
	st, err := openUtilityStore(g.store, false) // read-only; nil when there is no store yet
	if err != nil {
		return fail(err)
	}
	if st != nil {
		in.Jobs, err = st.Jobs(ctx, time.Time{}, time.Time{})
		if err == nil {
			in.Read, in.InHouse, err = st.InHouseReadback(ctx)
		}
		if err == nil {
			in.Readback, err = st.Readbacks(ctx)
		}
		st.Close()
		if err != nil {
			return fail(err)
		}
	}
	h := monitor.TrackInHouse(in)
	dir, _, err := orchestrator.NewRunFolder(g.runsDir(), time.Now())
	if err != nil {
		return fail(err)
	}
	abs, err := filepath.Abs(pos[0])
	if err != nil {
		abs = pos[0]
	}
	out := inHouseOutput{InHouse: h, Extract: abs, Out: dir, Run: run}
	if err := writeFileJSON(filepath.Join(dir, "inhouse.json"), out); err != nil {
		return fail(err)
	}
	if err := writeInHouseCSV(filepath.Join(dir, "inhouse.csv"), h); err != nil {
		return fail(err)
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	if h.Summary.NeedAttention > 0 {
		return exitProblems
	}
	return exitOK
}

// readInHouseOnly is `monitor inhouse --refresh` without an extract.
func readInHouseOnly(ctx context.Context, g *globals, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	run, err := refreshInHouse(ctx, g, stderr)
	var read *store.InHouseRead
	if err == nil {
		var st *store.Store
		if st, err = store.OpenReadOnly(g.store); err == nil {
			read, _, err = st.InHouseReadback(ctx)
			st.Close()
		}
	}
	if err == nil {
		err = writeJSON(stdout, struct {
			Read *store.InHouseRead `json:"read"`
			Run  string             `json:"run"`
		}{read, run})
	}
	if err != nil {
		fmt.Fprintln(stderr, "monitor:", err)
		return exitError
	}
	return exitOK
}

// refreshInHouse reads the business date and every reservation OPERA Cloud has in house, and
// saves them as the in-house read-back. The client refuses anything but a GET; the calls are
// logged as a run of the job store.
func refreshInHouse(ctx context.Context, g *globals, stderr io.Writer) (string, error) {
	calls := &callLog{stderr: stderr}
	client, err := connectWith(g, true, calls, stderr)
	if err != nil {
		return "", err
	}
	st, err := store.Open(g.store) // the read-back is written: a post running now holds the lock
	if err != nil {
		return "", err
	}
	defer st.Close()
	_, run, err := orchestrator.NewRunFolder(g.runsDir(), time.Now())
	if err != nil {
		return "", err
	}
	calls.start(st, run)
	if err := st.StartRun(ctx, run, "monitor inhouse"); err != nil {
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
	found, err := client.ReservationsInHouse(ctx)
	if err != nil {
		return finish(err)
	}
	if err := st.ReplaceInHouseReadback(ctx, run, bd, readbacks(found)); err != nil {
		return finish(err)
	}
	st.FinishRun(ctx, run, fmt.Sprintf(`{"businessDate":%q,"inHouse":%d}`, bd, len(found)))
	return run, nil
}

// writeInHouseCSV writes every in-house reservation with its state (IDs, room and dates, no
// names).
func writeInHouseCSV(path string, h monitor.InHouse) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	w.Write([]string{"state", "v5_id", "v5_confirmation", "oc_id", "oc_confirmation", "room", "arrival", "departure", "share_id", "issue", "next"})
	for _, r := range h.Rows {
		w.Write([]string{r.State, r.V5ID, r.V5Confirmation, r.OCID, r.OCConfirmation, r.Room, r.Arrival, r.Departure, r.ShareID, r.Issue, r.Next})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
