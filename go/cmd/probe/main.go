// Command probe collects V5 data for the migration next to the OXI XML export (design doc "OXI
// probe and Oracle extract source"): it receives OXI messages into probe.db (HTTP listener or
// export folder), runs a read-only Oracle extract of the V5 database into CSVs with today's
// headers, and lists the gaps between the two as a resync list. It never writes to V5 and never
// calls OPERA Cloud. See README.md in this folder.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"oxi2ohip/internal/probe/capture"
	"oxi2ohip/internal/probe/config"
	"oxi2ohip/internal/probe/extract"
	"oxi2ohip/internal/probe/gap"
	"oxi2ohip/internal/probe/inspect"
	"oxi2ohip/internal/probe/store"
)

const usage = `probe: OXI capture and V5 Oracle extract for the migration (never writes to V5 or OPERA Cloud)

Usage:
  probe listen  [--env probe.env]                 HTTP listener for OXI (and the folder watch when PROBE_WATCH_DIR is set)
  probe watch   [--env probe.env]                 watch the OXI export folder (PROBE_WATCH_DIR) into probe.db
  probe replay  [--env probe.env] --dir <folder>  read an export folder into probe.db once
  probe extract [--env probe.env] [--kinds future,inhouse,block,blockcount] [--every 2h]
                                                  read-only Oracle extract into probe.db and CSVs
  probe check   [--env probe.env] [--out <folder>] [--merge 5] [--grid]
                                                  compare OXI messages with the latest extract; write the resync list
  probe status  [--env probe.env]                 messages, records, extracts and gaps (JSON)
  probe sql     <businessdate|future|inhouse|block|blockcount>  print a built-in query, to copy into PROBE_QUERY_DIR
  probe inspect [--title <text>] [--depth 12] [--max 3000]
                                                  look-only Java Access Bridge view of the OPERA client (Windows)
`

func main() {
	log.SetFlags(log.LstdFlags)
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "listen":
		err = listen(ctx, args)
	case "watch":
		err = watch(ctx, args)
	case "replay":
		err = replay(ctx, args)
	case "extract":
		err = runExtract(ctx, args)
	case "check":
		err = check(ctx, args)
	case "status":
		err = status(ctx, args)
	case "sql":
		err = printSQL(args)
	case "inspect":
		err = runInspect(args)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		log.Printf("error: %v", err)
		os.Exit(1)
	}
}

// load parses the common --env flag plus the command's own flags.
func load(name string, args []string, more func(*flag.FlagSet)) (config.Config, *flag.FlagSet, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	env := fs.String("env", "probe.env", "settings file (KEY=VALUE, see probe.env.example)")
	if more != nil {
		more(fs)
	}
	if err := fs.Parse(args); err != nil {
		return config.Config{}, nil, err
	}
	path := *env
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && path == "probe.env" {
		path = "" // no settings file: defaults
	}
	c, err := config.Load(path)
	return c, fs, err
}

func openStore(c config.Config) (*store.DB, error) {
	if dir := filepath.Dir(c.DB); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	return store.Open(c.DB)
}

func ingester(c config.Config, db *store.DB) (*capture.Ingester, error) {
	if c.BridgeDir != "" && c.WatchDir != "" {
		a, _ := filepath.Abs(c.BridgeDir)
		b, _ := filepath.Abs(c.WatchDir)
		if a == b {
			return nil, errors.New("PROBE_BRIDGE_DIR and PROBE_WATCH_DIR must be different folders")
		}
	}
	return &capture.Ingester{DB: db, BridgeDir: c.BridgeDir}, nil
}

func listen(ctx context.Context, args []string) error {
	c, _, err := load("listen", args, nil)
	if err != nil {
		return err
	}
	db, err := openStore(c)
	if err != nil {
		return err
	}
	defer db.Close()
	in, err := ingester(c, db)
	if err != nil {
		return err
	}
	if c.WatchDir != "" {
		go in.Watch(ctx, c.WatchDir, c.BridgeDir, c.WatchEvery, log.Printf)
		log.Printf("watching %s every %s", c.WatchDir, c.WatchEvery)
	}
	who := "loopback only"
	if len(c.Allow) > 0 {
		var s []string
		for _, p := range c.Allow {
			s = append(s, p.String())
		}
		who = strings.Join(s, ", ")
	}
	scheme := "http"
	if c.TLSCert != "" {
		scheme = "https"
	}
	log.Printf("OXI listener on %s://%s/oxi (clients: %s); no RESULT messages are sent back", scheme, c.Listen, who)
	return capture.Serve(ctx, c.Listen, c.TLSCert, c.TLSKey, capture.Handler(in, c.Allow, log.Printf))
}

func watch(ctx context.Context, args []string) error {
	c, _, err := load("watch", args, nil)
	if err != nil {
		return err
	}
	if c.WatchDir == "" {
		return errors.New("no PROBE_WATCH_DIR")
	}
	db, err := openStore(c)
	if err != nil {
		return err
	}
	defer db.Close()
	in, err := ingester(c, db)
	if err != nil {
		return err
	}
	log.Printf("watching %s every %s (read only: nothing is moved or deleted there)", c.WatchDir, c.WatchEvery)
	return in.Watch(ctx, c.WatchDir, c.BridgeDir, c.WatchEvery, log.Printf)
}

func replay(ctx context.Context, args []string) error {
	var dir string
	c, _, err := load("replay", args, func(fs *flag.FlagSet) { fs.StringVar(&dir, "dir", "", "export folder to read") })
	if err != nil {
		return err
	}
	if dir == "" {
		return errors.New("--dir is required")
	}
	c.WatchDir = dir
	db, err := openStore(c)
	if err != nil {
		return err
	}
	defer db.Close()
	in, err := ingester(c, db)
	if err != nil {
		return err
	}
	n, err := in.ScanFolder(ctx, dir, c.BridgeDir, nil)
	log.Printf("replay of %s: %d read (%d repeats, %d do not parse), %d failed, %d left (changed in the last seconds)",
		dir, n.Read, n.Repeats, n.ParseErrors, n.Failed, n.Skipped)
	return err
}

func runExtract(ctx context.Context, args []string) error {
	var kinds string
	var every time.Duration
	c, _, err := load("extract", args, func(fs *flag.FlagSet) {
		fs.StringVar(&kinds, "kinds", "future,inhouse,block,blockcount", "extracts to run")
		fs.DurationVar(&every, "every", 0, "run again at this interval (e.g. 2h); 0 runs once")
	})
	if err != nil {
		return err
	}
	ks, err := extract.ParseKinds(kinds)
	if err != nil {
		return err
	}
	db, err := openStore(c)
	if err != nil {
		return err
	}
	defer db.Close()
	src, dialect, err := extract.OpenOracle(c)
	if err != nil {
		return err
	}
	defer src.Close()
	o := extract.Options{Resort: c.Resort, Kinds: ks, QueryDir: c.QueryDir, OutDir: c.ExtractDir, History: c.ExtractHistory,
		Timeout: c.QueryTimeout, RowLimit: c.RowLimit, Dialect: dialect, BlockExclude: c.BlockExclude}
	for {
		bdate, results, err := extract.Run(ctx, src, db, o)
		if err != nil {
			if every == 0 {
				return err
			}
			log.Printf("extract: %v", err)
		} else {
			log.Printf("extract: business date %s", bdate)
			failed := 0
			for _, r := range results {
				switch {
				case r.Err != nil:
					failed++
					log.Printf("  %s: failed: %v", r.Kind, r.Err)
				case r.Kind == extract.BlockCount:
					log.Printf("  %s: %d active blocks", r.Kind, r.Rows)
				default:
					log.Printf("  %s: %d rows → %s", r.Kind, r.Rows, r.CSV)
				}
				if len(r.Dropped) > 0 {
					log.Printf("  %s: columns left out (not read by the tool): %s", r.Kind, strings.Join(r.Dropped, ", "))
				}
			}
			if failed > 0 && every == 0 {
				return fmt.Errorf("%d extract(s) failed", failed)
			}
		}
		if every == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

func check(ctx context.Context, args []string) error {
	var out string
	var merge int
	var grid bool
	c, _, err := load("check", args, func(fs *flag.FlagSet) {
		fs.StringVar(&out, "out", "", "folder for gaps.csv and the resync files (default: <PROBE_EXTRACT_DIR>/resync)")
		fs.IntVar(&merge, "merge", 5, "confirmation numbers at most this far apart share one From-To range")
		fs.BoolVar(&grid, "grid", false, "also compare the block grid per night (field pairing not proven yet)")
	})
	if err != nil {
		return err
	}
	if out == "" {
		out = filepath.Join(c.ExtractDir, "resync")
	}
	db, err := openStore(c)
	if err != nil {
		return err
	}
	defer db.Close()
	rep, err := gap.Check(ctx, db, gap.Options{OutDir: out, MergeGap: merge, Grid: grid})
	if err != nil {
		return err
	}
	count := map[string]int{}
	for _, g := range rep.Gaps {
		count[g.Kind+" "+g.Gap]++
	}
	log.Printf("check %d (business date %s): %d gaps %v; %d resync ranges, %d blocks to resync",
		rep.CheckID, rep.BusinessDate, len(rep.Gaps), count, len(rep.Ranges), len(rep.Blocks))
	if rep.BlockCountV5 >= 0 {
		log.Printf("  active blocks: %d in V5, %d from OXI", rep.BlockCountV5, rep.BlockCountOXI)
	}
	for _, f := range rep.Files {
		log.Printf("  %s", f)
	}
	return nil
}

func status(ctx context.Context, args []string) error {
	c, _, err := load("status", args, nil)
	if err != nil {
		return err
	}
	db, err := openStore(c)
	if err != nil {
		return err
	}
	defer db.Close()
	st, err := db.Status(ctx)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(st)
}

func printSQL(args []string) error {
	if len(args) != 1 {
		return errors.New("probe sql <businessdate|future|inhouse|block|blockcount>")
	}
	q, err := extract.BuiltinSQL(args[0])
	if err != nil {
		return err
	}
	fmt.Print(q)
	return nil
}

func runInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	o := inspect.Options{}
	fs.StringVar(&o.Title, "title", "", "part of the OPERA window title to inspect; empty lists the Java windows")
	fs.IntVar(&o.MaxDepth, "depth", 12, "deepest level printed")
	fs.IntVar(&o.MaxNodes, "max", 3000, "most elements printed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return inspect.Run(os.Stdout, o)
}
