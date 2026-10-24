package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"oxi2ohip/internal/legacydb"
	"oxi2ohip/internal/store"
)

// runStore handles `store import-legacy <data.db>` and `store export-legacy <data.db>`: share
// migration state with the old tool's database (decisions.md 2026-10-24). No OHIP call. The
// report holds counts and the conflicting IDs only; exit 1 when there are conflicts.
func runStore(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "import-legacy" && args[0] != "export-legacy") {
		fmt.Fprintln(stderr, "usage: oxi2ohip store import-legacy <data.db> | store export-legacy <data.db>")
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("store "+sub, g, stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	path := fs.Arg(0)
	if path == "" || fs.NArg() > 1 {
		fmt.Fprintf(stderr, "usage: oxi2ohip store %s <data.db>\n", sub)
		return exitError
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "store %s: %v\n", sub, err)
		return exitError
	}

	var rep legacydb.Report
	if sub == "import-legacy" {
		st, err := store.Open(g.store)
		if err != nil {
			return fail(err)
		}
		defer st.Close()
		run := "import-legacy-" + time.Now().Format("20060102-150405.000000")
		if err := st.StartRun(ctx, run, "import-legacy"); err != nil {
			return fail(err)
		}
		rep, err = legacydb.Import(ctx, path, st)
		summary, _ := json.Marshal(rep)
		st.FinishRun(ctx, run, string(summary))
		if err != nil {
			return fail(err)
		}
	} else {
		st, err := store.OpenReadOnly(g.store)
		if errors.Is(err, os.ErrNotExist) {
			return fail(fmt.Errorf("no job store at %s", g.store))
		}
		if err != nil {
			return fail(err)
		}
		defer st.Close()
		if rep, err = legacydb.Export(ctx, st, path); err != nil {
			return fail(err)
		}
	}
	if rep.Blocks > 0 {
		fmt.Fprintf(stderr, "note: %d blocks not shared (the old tool keys blocks by number, oxi2ohip by V5 block code)\n", rep.Blocks)
	}
	if err := writeJSON(stdout, rep); err != nil {
		return fail(err)
	}
	if len(rep.Conflicts) > 0 {
		fmt.Fprintf(stderr, "%d records were created on both sides with different OPERA Cloud IDs: check them in OPERA Cloud\n", len(rep.Conflicts))
		return exitProblems
	}
	return exitOK
}
