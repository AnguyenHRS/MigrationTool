package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/jsonout"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

const utilityUsage = "usage: oxi2ohip utility check <kind> <file.csv> | utility post [--dry-run] <kind> <file.csv>  (kinds: room-status)"

// utilityRun is what `utility post` prints, with --dry-run and without. Fields are in sorted
// key order.
type utilityRun struct {
	Kind    string           `json:"kind"`
	Mode    string           `json:"mode"` // "dry-run" or "post"
	Out     string           `json:"out"`  // the run folder
	Rows    []utility.Result `json:"rows"`
	Run     string           `json:"run"`
	Summary utility.Summary  `json:"summary"`
}

// dryRunRequest is one planned request file, as `post --dry-run` writes them.
type dryRunRequest struct {
	Body      json.RawMessage `json:"body"`
	Method    string          `json:"method"`
	Operation string          `json:"operation"`
	Path      string          `json:"path"`
}

// runUtility handles the CSV utilities (phase 16a: room status):
//   - `utility check <kind> <csv>`: parse the file and read OPERA Cloud (read-only transport);
//     prints one result per line, exit 1 when a line has an error;
//   - `utility post --dry-run <kind> <csv>`: the same check, then the planned requests in a run
//     folder next to the job store (read-only: no change in the cloud or the store);
//   - `utility post <kind> <csv>`: the same check, then the requests sent and read back, one job
//     per row; exit 1 when a row is invalid or failed.
func runUtility(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "utility:", err)
		return exitError
	}
	if len(args) == 0 || (args[0] != "check" && args[0] != "post") {
		fmt.Fprintln(stderr, utilityUsage)
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("utility "+sub, g, stderr)
	dryRun := fs.Bool("dry-run", false, "post: write the planned requests instead of posting")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	pos := fs.Args()
	if len(pos) >= 2 { // flags may also follow the kind and the file
		if err := fs.Parse(pos[2:]); err != nil {
			return exitError
		}
		pos = pos[:2]
	}
	if len(pos) != 2 || fs.NArg() != 0 || (sub == "check" && *dryRun) {
		fmt.Fprintln(stderr, utilityUsage)
		return exitError
	}
	kind, path := pos[0], pos[1]
	if kind != utility.KindRoomStatus {
		return fail(fmt.Errorf("unknown kind %q (built so far: room-status)", kind))
	}
	rows, err := csvin.Load(path, utility.RoomStatusColumns)
	if err != nil {
		return fail(err)
	}
	set, err := mapping.Load(g.mapping)
	if err != nil {
		return fail(err)
	}
	live := sub == "post" && !*dryRun

	calls := &callLog{stderr: stderr}
	client, err := connectWith(g, !live, calls.record, stderr)
	if err != nil {
		return fail(err)
	}
	st, err := openUtilityStore(g.store, live)
	if err != nil {
		return fail(err)
	}
	if st != nil {
		defer st.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// A live post is a run of the job store from its first call, so the HttpRequest rows hold the
	// reads before the post too (a re-run that sends nothing shows its reads only).
	var dir, run string
	if live {
		if dir, run, err = orchestrator.NewRunFolder(filepath.Dir(g.store), time.Now()); err != nil {
			return fail(err)
		}
		calls.start(st, run)
		if err := st.StartRun(ctx, run, "utility "+kind); err != nil {
			return fail(err)
		}
	}
	cloud, err := client.HousekeepingRooms(ctx)
	if err != nil {
		return fail(err)
	}
	rs, err := utility.CheckRoomStatus(rows, set.File("RoomsMapping"), cloud, doneBefore(ctx, st))
	if err != nil {
		return fail(err)
	}
	if sub == "check" {
		if err := writeJSON(stdout, rs); err != nil {
			return fail(err)
		}
		if utility.HasErrors(rs) {
			return exitProblems
		}
		return exitOK
	}

	if !live {
		if dir, run, err = orchestrator.NewRunFolder(filepath.Dir(g.store), time.Now()); err != nil {
			return fail(err)
		}
	}
	out := utilityRun{Kind: kind, Mode: "dry-run", Out: dir, Run: run}
	if live {
		out.Mode = "post"
		if out.Summary, err = postRoomStatus(ctx, client, st, path, rs); err != nil {
			return fail(err)
		}
	} else if out.Summary, err = planRoomStatus(dir, rs); err != nil {
		return fail(err)
	}
	out.Rows = rs
	if err := writeFileJSON(filepath.Join(dir, "summary.json"), out); err != nil {
		return fail(err)
	}
	if live {
		if b, err := json.Marshal(out.Summary); err == nil {
			st.FinishRun(ctx, run, string(b))
		}
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	if out.Summary.Invalid > 0 || out.Summary.Failed > 0 {
		return exitProblems
	}
	return exitOK
}

// openUtilityStore opens the job store for a live post; a check or dry run reads it when it
// exists and never creates or changes it (nil: no store yet).
func openUtilityStore(path string, live bool) (*store.Store, error) {
	if live {
		return store.Open(path)
	}
	st, err := store.OpenReadOnly(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return st, err
}

// doneBefore tells whether an earlier run set a room to a status (a done job): a re-run never
// sends it again, even when the hotel changed the room since.
func doneBefore(ctx context.Context, st *store.Store) func(room, status string) bool {
	if st == nil {
		return nil
	}
	return func(room, status string) bool {
		j, ok, err := st.Get(ctx, store.EntityRoomStatus, room, status)
		return err == nil && ok && j.Status == store.Done
	}
}

// planRoomStatus writes one request file per status (requests/<seq>-roomStatus-<status>.json).
func planRoomStatus(dir string, rs []utility.Result) (utility.Summary, error) {
	sum := utility.PlanSummary(rs)
	reqDir := filepath.Join(dir, "requests")
	if err := os.MkdirAll(reqDir, 0o755); err != nil {
		return sum, err
	}
	for i, c := range utility.PlanRoomStatus(rs) {
		body, err := ohip.RoomStatusBody(c.Rooms, c.Status)
		if err != nil {
			return sum, err
		}
		req := dryRunRequest{Body: body, Method: "PUT", Operation: "putRoomRelatedStatus", Path: "/hsk/v1/hotels/{hotelId}/rooms/status"}
		name := fmt.Sprintf("%04d-%s-%s.json", i+1, store.EntityRoomStatus, c.Status)
		if err := writeFileJSON(filepath.Join(reqDir, name), req); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

// postRoomStatus sends the rows to OPERA Cloud; the run of the job store is already started.
func postRoomStatus(ctx context.Context, client *ohip.Client, st *store.Store, path string, rs []utility.Result) (utility.Summary, error) {
	hash, err := utility.FileHash(path)
	if err != nil {
		return utility.Summary{}, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return utility.PostRoomStatus(ctx, client, st, abs, hash, rs)
}

func writeFileJSON(path string, v any) error {
	b, err := jsonout.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
