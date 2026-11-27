package cli

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/update"
	"oxi2ohip/internal/utility"
)

const updateUsage = "usage: oxi2ohip update list | update template <action> | update check <action> [file.csv] | update post [--dry-run] [--limit <n>] [--accept-sync-folder] [--restore-store | --new-store <hotel code> | --adopt-store] <action> [file.csv]"

// updateAction is one line of `update list`. Fields are in sorted key order.
type updateAction struct {
	Columns  []string        `json:"columns,omitempty"`
	File     bool            `json:"file"`
	Group    string          `json:"group,omitempty"` // Update missing data: Profile, Reservation, Block
	Name     string          `json:"name"`
	Screen   string          `json:"screen,omitempty"`   // an app screen of its own (phase 41a)
	Template []update.Column `json:"template,omitempty"` // the CSV template's columns
	Title    string          `json:"title"`
}

// runUpdate handles "Update OPERA Cloud" (phase 22c): changes made to OPERA Cloud after the
// migration, one action each (internal/update):
//   - `update list`: the actions, in tab order;
//   - `update check <action> [file.csv]`: read OPERA Cloud (read-only transport) and print one
//     result per record, exit 1 when one has an error;
//   - `update post --dry-run <action> [file.csv]`: the same check, then the planned requests in
//     a run folder next to the job store (no change in the cloud or the store);
//   - `update post <action> [file.csv]`: the same check, then the requests sent and read back;
//     `--limit <n>` sends at most n lines (phase 24a);
//   - `update template <action>`: the CSV template of an Update missing data field (header and
//     one example line).
func runUpdate(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "update:", err)
		return exitError
	}
	if len(args) == 1 && args[0] == "list" {
		var out []updateAction
		for _, a := range update.List() {
			in := a.Input()
			u := updateAction{Columns: in.Columns, File: in.File, Name: a.Name(), Title: a.Title()}
			if t, ok := a.(update.Templated); ok {
				u.Group, u.Template = t.Group(), t.Template()
			}
			if sc, ok := a.(update.Screened); ok {
				u.Screen = sc.Screen()
			}
			out = append(out, u)
		}
		if err := writeJSON(stdout, out); err != nil {
			return fail(err)
		}
		return exitOK
	}
	if len(args) == 2 && args[0] == "template" {
		return updateTemplate(args[1], stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "check" && args[0] != "post") {
		fmt.Fprintln(stderr, updateUsage)
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("update "+sub, g, stderr)
	dryRun := fs.Bool("dry-run", false, "post: write the planned requests instead of posting")
	limit := fs.Int("limit", 0, "post: send at most n lines (0 = all)")
	var sf storeFlags
	addStoreFlags(fs, &sf)
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	pos := fs.Args()
	if len(pos) >= 1 { // flags may also follow the action and the file
		n := min(len(pos), 2)
		if len(pos) > 1 && strings.HasPrefix(pos[1], "-") {
			n = 1
		}
		if err := fs.Parse(pos[n:]); err != nil {
			return exitError
		}
		pos = pos[:n]
	}
	if len(pos) == 0 || fs.NArg() != 0 || (sub == "check" && (*dryRun || *limit != 0)) || *limit < 0 || (sf.any() && (sub != "post" || *dryRun)) {
		fmt.Fprintln(stderr, updateUsage)
		return exitError
	}
	action, ok := update.Lookup(pos[0])
	if !ok {
		return fail(fmt.Errorf("unknown action %q (actions: %s)", pos[0], strings.Join(update.Names(), ", ")))
	}
	in := action.Input()
	switch {
	case in.File && len(pos) != 2:
		return fail(fmt.Errorf("%s reads a CSV file: update %s %s <file.csv>", action.Name(), sub, action.Name()))
	case !in.File && len(pos) != 1:
		return fail(fmt.Errorf("%s reads the job store, not a file", action.Name()))
	}

	settings, err := config.LoadSettings(g.settings)
	if err != nil {
		return fail(err)
	}
	env := update.Env{Settings: settings}
	if in.File {
		if env.Rows, err = csvin.LoadAliased(pos[1], in.RequiredColumns(), in.Aliases); err != nil {
			return fail(err)
		}
		env.File = pos[1]
	}
	if _, ok := action.(update.Templated); ok { // its V5 codes go through the mapping
		common, err := loadCommonInput(g, "", stderr)
		if err != nil {
			return fail(err)
		}
		env.Resolver, env.HotelID = common.resolver, common.hotel
	}
	// A check or plan never creates the store. A live post creates it only for an action that
	// reads a file: one reading the store's records stops when there is none.
	live := sub == "post" && !*dryRun
	var key store.HotelKey
	_, statErr := os.Stat(g.store)
	if statErr == nil || (live && (in.File || sf.restore || sf.newStore != "")) {
		if live {
			// The hotel's post lock, then the post's store checks (phases 32e, 32m, 32n).
			var release func() error
			if env.Store, key, release, err = openLivePostStore(ctx, g, sf, stderr); err != nil {
				return fail(err)
			}
			defer release()
		} else if env.Store, err = openUtilityStore(g.store, false); err != nil {
			return fail(err)
		}
		if env.Store != nil {
			defer env.Store.Close()
		}
	}
	// Settings and input an action needs are checked before any call. A live post with no store
	// file: a hotel that has posted lost its store (phase 32n), which is said as such rather than
	// as "no job store".
	verr := action.Validate(env)
	if live && env.Store == nil {
		if err := lostStore(ctx, g); err != nil {
			return fail(err)
		}
	}
	if verr != nil {
		return fail(verr)
	}

	calls := &callLog{stderr: stderr}
	// The actions read and write env.Workers() records at once: one kept connection each (32j).
	client, closeIdle, err := connectBreaker(g, !live, calls, nil, env.Workers(), stderr)
	if err != nil {
		return fail(err)
	}
	defer closeIdle()
	env.Cloud = client
	ctx, cancel := context.WithTimeout(ctx, 4*time.Hour) // thousands of records, two calls each
	defer cancel()
	var dir, run string
	if live {
		if dir, run, err = orchestrator.NewRunFolder(g.runsDir(), time.Now()); err != nil {
			return fail(err)
		}
		// An interrupted post summed up and a used store copied before the run (phase 32n).
		if err := beforeLiveRun(ctx, env.Store, g.runsDir(), run, stderr); err != nil {
			return fail(err)
		}
		calls.start(env.Store, run)
		if err := env.Store.StartPostRun(ctx, key, run, "update "+action.Name()); err != nil {
			return fail(err)
		}
		// Every accepted write's body kept in audit.db (phase 33b), drained when the run ends.
		defer openAudit(ctx, env.Store, g.store, calls, run, g.mapping, stderr)()
	}
	rows, err := action.Check(ctx, env)
	if err != nil {
		return fail(err)
	}
	if sub == "check" {
		if err := writeJSON(stdout, rows); err != nil {
			return fail(err)
		}
		if utility.HasErrors(rows) {
			return exitProblems
		}
		return exitOK
	}

	if !live {
		if dir, run, err = orchestrator.NewRunFolder(g.runsDir(), time.Now()); err != nil {
			return fail(err)
		}
	}
	update.Limit(rows, *limit)
	out := utilityRun{Kind: action.Name(), Mode: "dry-run", Out: dir, Run: run}
	if live {
		out.Mode = "post"
		if out.Summary, err = action.Post(ctx, env, rows); err != nil {
			return fail(err)
		}
	} else {
		reqs, err := action.Plan(env, rows)
		if err != nil {
			return fail(err)
		}
		for i, r := range reqs {
			if err := writeRequest(dir, i+1, action.Name(), r.Name, r.Method, r.Operation, r.Path, r.Body); err != nil {
				return fail(err)
			}
		}
		out.Summary = utility.PlanSummary(rows)
	}
	out.Rows = rows
	if err := writeFileJSON(filepath.Join(dir, "summary.json"), out); err != nil {
		return fail(err)
	}
	if live {
		if b, err := json.Marshal(out.Summary); err == nil {
			env.Store.FinishRun(ctx, run, string(b))
		}
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	if out.Summary.Invalid > 0 || out.Summary.Failed > 0 || out.Summary.Waiting > 0 || out.Summary.Differs > 0 {
		return exitProblems
	}
	return exitOK
}

// updateTemplate prints the CSV template of a field action: its header and one example line.
func updateTemplate(name string, stdout, stderr io.Writer) int {
	a, ok := update.Lookup(name)
	if !ok {
		fmt.Fprintf(stderr, "update: unknown action %q (actions: %s)\n", name, strings.Join(update.Names(), ", "))
		return exitError
	}
	t, ok := a.(update.Templated)
	if !ok {
		fmt.Fprintf(stderr, "update: %s reads the job store: it has no CSV template\n", name)
		return exitError
	}
	var head, example []string
	for _, c := range t.Template() {
		head, example = append(head, c.Name), append(example, c.Example)
	}
	w := csv.NewWriter(stdout)
	w.Write(head)
	w.Write(example)
	w.Flush()
	if err := w.Error(); err != nil {
		fmt.Fprintln(stderr, "update:", err)
		return exitError
	}
	return exitOK
}

// lostStore is the refusal of a live update post that finds no job store while the hotel has
// posted (phase 32n): the hotel's record, or the runs folder's history, says so. A .env that
// cannot be read is left to the connection, which says why.
func lostStore(ctx context.Context, g *globals) error {
	if key, err := hotelKey(g); err == nil {
		if err := store.CheckIdentity(ctx, nil, g.store, key, false); err != nil {
			return err
		}
	}
	if store.HasPostHistory(g.runsDir()) {
		return store.MissingError(g.store)
	}
	return nil
}
