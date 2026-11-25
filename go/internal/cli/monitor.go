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
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

const monitorUsage = "usage: oxi2ohip monitor reservations <extract.xlsx|.csv> [--refresh] [--since <older extract>]\n" +
	"       oxi2ohip monitor availability <report.txt> [<extract>] [--room-types f] [--room-status f] [--blocks dir] [--refresh] [--from YYYY-MM-DD] [--to YYYY-MM-DD]\n" +
	"       oxi2ohip monitor inhouse <in-house extract.csv|.xlsx> [--refresh]"

// trackingOutput is the command's JSON: the tracking plus where it was written.
type trackingOutput struct {
	monitor.Tracking
	Extract string `json:"extract"`
	Out     string `json:"out"`
	Run     string `json:"run,omitempty"` // the Refresh's run in the job store (its HttpRequest rows)
}

// runMonitor handles `monitor reservations` (phase 20f): the V5 future reservations extract
// compared with the job store and the saved read-back. Offline unless --refresh: then OPERA
// Cloud is read by arrival range through a read-only client (GETs only) and the read-back is
// saved before the comparison. It never posts.
func runMonitor(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "monitor:", err)
		return exitError
	}
	if len(args) > 0 && args[0] == "availability" {
		return runMonitorAvailability(ctx, args[1:], g, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "inhouse" {
		return runMonitorInHouse(ctx, args[1:], g, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "reservations" {
		fmt.Fprintln(stderr, monitorUsage)
		return exitError
	}
	fs := newFlagSet("monitor reservations", g, stderr)
	refresh := fs.Bool("refresh", false, "read OPERA Cloud by arrival range first (GETs only) and save the read-back")
	since := fs.String("since", "", "an older extract: list what is new, changed and cancelled since (a report only)")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	pos := fs.Args()
	if len(pos) >= 1 { // flags may also follow the extract
		if err := fs.Parse(pos[1:]); err != nil {
			return exitError
		}
		pos = pos[:1]
	}
	if len(pos) != 1 || fs.NArg() != 0 {
		fmt.Fprintln(stderr, monitorUsage)
		return exitError
	}
	ext, err := v5extract.Load(pos[0])
	if err != nil {
		return fail(err)
	}
	in := monitor.Input{Extract: ext}
	if *since != "" {
		if in.Since, err = v5extract.Load(*since); err != nil {
			return fail(err)
		}
		in.HasSince = true
	}
	settings, err := config.LoadSettings(g.settings)
	if err != nil {
		return fail(err)
	}
	in.UseDefault = settings.UseDefaultMappingValue
	in.KeyColumn = settings.ExtractIDColumn
	if set, err := mapping.Load(g.mapping); err == nil {
		in.RoomTypes, in.Rates = set.File("RoomTypesMapping"), set.File("RatePlanMapping")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Minute)
	defer cancel()
	var run string
	if *refresh {
		if run, err = refreshReadback(ctx, g, ext, stderr); err != nil {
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
			in.Readback, err = st.Readbacks(ctx)
		}
		if err == nil {
			in.Ranges, err = st.ReadbackRanges(ctx)
		}
		if err == nil {
			in.ShareLegs, err = st.ShareLegRows(ctx)
		}
		st.Close()
		if err != nil {
			return fail(err)
		}
	}
	t := monitor.Track(in)
	dir, _, err := orchestrator.NewRunFolder(g.runsDir(), time.Now())
	if err != nil {
		return fail(err)
	}
	abs, err := filepath.Abs(pos[0])
	if err != nil {
		abs = pos[0]
	}
	out := trackingOutput{Tracking: t, Extract: abs, Out: dir, Run: run}
	if out.Ranges == nil {
		out.Ranges = []store.ReadbackRange{}
	}
	if err := writeFileJSON(filepath.Join(dir, "tracking.json"), out); err != nil {
		return fail(err)
	}
	if err := writeTrackingCSV(filepath.Join(dir, "tracking.csv"), t); err != nil {
		return fail(err)
	}
	if err := writeSharesCSV(filepath.Join(dir, "shares.csv"), t.Shares); err != nil {
		return fail(err)
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	if t.Summary.NeedAttention > 0 {
		return exitProblems
	}
	return exitOK
}

// refreshReadback reads every reservation arriving from the extract's first to its last
// arrival and saves it as the read-back. The client refuses anything but a GET (ohip.ReadOnly);
// the calls are logged as a run of the job store, so the run's HttpRequest rows show them.
func refreshReadback(ctx context.Context, g *globals, ext []v5extract.Reservation, stderr io.Writer) (string, error) {
	first, last := ext[0].Arrival, ext[0].Arrival
	for _, r := range ext {
		if r.Arrival < first {
			first = r.Arrival
		}
		if r.Arrival > last {
			last = r.Arrival
		}
	}
	from, err := time.Parse("2006-01-02", first)
	if err != nil {
		return "", err
	}
	to, err := time.Parse("2006-01-02", last)
	if err != nil {
		return "", err
	}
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
	if err := st.StartRun(ctx, run, "monitor reservations"); err != nil {
		return "", err
	}
	found, err := client.ReservationsByArrival(ctx, from, to)
	if err != nil {
		st.FinishRun(ctx, run, fmt.Sprintf(`{"error":%q}`, err.Error()))
		return "", err
	}
	if err := st.ReplaceReadback(ctx, first, last, run, readbacks(found)); err != nil {
		return "", err
	}
	st.FinishRun(ctx, run, fmt.Sprintf(`{"from":%q,"read":%d,"to":%q}`, first, len(found), last))
	return run, nil
}

func readbacks(found []ohip.TrackedReservation) []store.Readback {
	out := make([]store.Readback, 0, len(found))
	for _, f := range found {
		if f.ID == "" || f.Arrival == "" {
			continue
		}
		out = append(out, store.Readback{DstID: f.ID, Confirmation: f.Confirmation, PMSID: f.PMSID, Arrival: f.Arrival,
			Departure: f.Departure, RoomType: f.RoomType, RoomTypeCharged: f.RoomTypeCharged, RateCode: f.RateCode,
			BlockCode: f.BlockCode, Status: f.Status, Shared: f.Shared, Room: f.Room})
	}
	return out
}

// writeTrackingCSV writes the reservations that need attention (codes and dates, no names).
func writeTrackingCSV(path string, t monitor.Tracking) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	w.Write([]string{"kind", "v5_id", "v5_confirmation", "oc_id", "oc_confirmation", "arrival", "departure", "room_type", "issue", "next"})
	for _, r := range t.Rows {
		w.Write([]string{r.Kind, r.V5ID, r.V5Confirmation, r.OCID, r.OCConfirmation, r.Arrival, r.Departure, r.RoomType, r.Issue, r.Next})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeSharesCSV writes Share tracking (37i): one line per leg other than the main one (IDs
// and states, no names). A group whose legs are all unknown still has a line per leg.
func writeSharesCSV(path string, groups []monitor.ShareGroup) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	w.Write([]string{"main_v5", "main_oc", "leg_v5", "leg_oc", "state", "reason", "joined_expected"})
	for _, g := range groups {
		count := fmt.Sprintf("%d/%d", g.Joined, g.Expected)
		for _, l := range g.Legs {
			w.Write([]string{g.MainV5, g.MainOC, l.V5, l.OC, l.State, l.Reason, count})
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
