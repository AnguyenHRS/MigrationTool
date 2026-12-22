// Package cli is the oxi2ohip command line: it migrates OPERA V5 OXI XML exports to OPERA
// Cloud through OHIP. The command set and output format follow ../docs/cli-contract.md. The
// desktop UI (phase 9) runs the same commands through Run, so the two never drift.
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"oxi2ohip/internal/store"
)

// Exit codes from docs/cli-contract.md.
const (
	exitOK       = 0
	exitProblems = 1 // validation problems found
	exitError    = 2
)

// globals are the flags every command accepts (docs/cli-contract.md). The rest of the
// global flags are added in the phase that first uses them.
type globals struct {
	env       string
	settings  string
	mapping   string
	catalogue string
	tokens    string
	store     string
	verbose   bool
}

// runsDir is where the run folders of g.store go: next to it, or the sibling runs/ of a store
// kept in a store/ folder (phase 34a, store.RunsDir).
func (g globals) runsDir() string { return store.RunsDir(g.store) }

// defaultTokens is the token file read when --tokens is not given; it may be absent.
const defaultTokens = "tokens.csv"

// Exit codes for callers of Run.
const (
	ExitOK       = exitOK
	ExitProblems = exitProblems
	ExitError    = exitError
)

// Run runs one command line (without the program name) and returns its exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return run(ctx, args, stdout, stderr)
}

// run is the process main without the exit, so tests can drive the CLI in-process.
// Global flags are accepted before or after the command name.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	g := globals{env: ".env", settings: "settings.json", mapping: "mapping", tokens: defaultTokens, store: "runs/store.db"}
	top := newFlagSet("oxi2ohip", &g, stderr)
	if err := top.Parse(args); err != nil {
		return exitError
	}
	rest := top.Args()
	if len(rest) == 0 {
		usage(stderr)
		return exitError
	}
	cmd, cmdArgs := rest[0], rest[1:]
	// The licence opens the whole tool (phase 30a): every command but version and license.
	// Every .env on the line is checked, so an --env after the command name cannot slip past.
	topSet := false
	top.Visit(func(f *flag.Flag) { topSet = topSet || f.Name == "env" })
	done, ok := openLicence(cmd, licenceEnvs(cmdArgs, g.env, topSet), stderr)
	if !ok {
		return exitError
	}
	defer done()
	switch cmd {
	case "version":
		fmt.Fprintf(stdout, "oxi2ohip %s (go)\n", version)
		return exitOK
	case "license":
		return runLicense(cmdArgs, &g, stdout, stderr)
	case "ping":
		fs := newFlagSet("ping", &g, stderr)
		if err := fs.Parse(cmdArgs); err != nil {
			return exitError
		}
		return runPing(ctx, g, stdout, stderr)
	case "mapping":
		return runMapping(ctx, cmdArgs, &g, stdout, stderr)
	case "catalogue":
		return runCatalogue(ctx, cmdArgs, &g, stdout, stderr)
	case "rate":
		return runRate(ctx, cmdArgs, &g, stdout, stderr)
	case "ar":
		return runAR(ctx, cmdArgs, &g, stdout, stderr)
	case "package":
		return runPackage(ctx, cmdArgs, &g, stdout, stderr)
	case "restriction":
		return runRestriction(ctx, cmdArgs, &g, stdout, stderr)
	case "post":
		return runPost(ctx, cmdArgs, &g, stdout, stderr)
	case "report":
		return runReport(ctx, cmdArgs, &g, stdout, stderr)
	case "audit":
		return runAudit(ctx, cmdArgs, &g, stdout, stderr)
	case "resolve":
		return runResolve(ctx, cmdArgs, &g, stdout, stderr)
	case "settings":
		return runSettings(ctx, cmdArgs, &g, stdout, stderr)
	case "store":
		return runStore(ctx, cmdArgs, &g, stdout, stderr)
	case "mcp":
		return runMCP(ctx, cmdArgs, &g, os.Stdin, stdout, stderr)
	case "transform":
		return runTransform(cmdArgs, &g, stdout, stderr)
	case "validate":
		return runValidate(ctx, cmdArgs, &g, stdout, stderr)
	case "utility":
		return runUtility(ctx, cmdArgs, &g, stdout, stderr)
	case "update":
		return runUpdate(ctx, cmdArgs, &g, stdout, stderr)
	case "monitor":
		return runMonitor(ctx, cmdArgs, &g, stdout, stderr)
	case "probe":
		return runProbe(ctx, cmdArgs, &g, stdout, stderr)
	case "osem":
		return runOSEM(ctx, cmdArgs, &g, stdout, stderr)
	case "emails":
		return runEmails(ctx, cmdArgs, &g, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", cmd)
		usage(stderr)
		return exitError
	}
}

// newFlagSet registers the global flags with the current values of g as defaults,
// so flags given before the command survive parsing the command's own flags.
func newFlagSet(name string, g *globals, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&g.env, "env", g.env, "path of the .env file")
	fs.StringVar(&g.settings, "settings", g.settings, "path of the settings JSON file")
	fs.StringVar(&g.mapping, "mapping", g.mapping, "folder of the mapping JSON files")
	fs.StringVar(&g.catalogue, "catalogue", g.catalogue, "catalogue snapshot folder, used with --offline")
	fs.StringVar(&g.tokens, "tokens", g.tokens, "payment-provider token file (CSV); never printed")
	fs.StringVar(&g.store, "store", g.store, "job store (SQLite); run folders go next to it")
	fs.BoolVar(&g.verbose, "verbose", g.verbose, "more output on stderr")
	return fs
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: oxi2ohip [--env path] [--settings path] [--mapping dir] [--catalogue dir] [--tokens file] [--store path] [--verbose] <command> [flags]")
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  version   print the version")
	fmt.Fprintln(w, "  ping      get a token and print the hotel's business date")
	fmt.Fprintln(w, "  mapping check [--offline]          list problems in the mapping files")
	fmt.Fprintln(w, "  catalogue snapshot --out <dir>     save the cloud reference lists (read-only)")
	fmt.Fprintln(w, "  transform profile <file.xml>       print the OHIP profile create body (offline)")
	fmt.Fprintln(w, "  transform reservation <file.xml>   print the OHIP reservation create body (offline)")
	fmt.Fprintln(w, "  validate <folder> [--offline]      list the problems of a folder; online also blocks and availability (read-only)")
	fmt.Fprintln(w, "  post --dry-run <folder>            plan all requests into a run folder (no cloud calls)")
	fmt.Fprintln(w, "  restriction show <start> <end> [--rate <code>] [--block <code>]  read the cloud restrictions (read-only)")
	fmt.Fprintln(w, "  ar accounts [--no <number>] [--name <name>]  list the hotel's AR accounts (read-only)")
	fmt.Fprintln(w, "  utility check|post [--dry-run] room-status <file.csv>  check or post a V5 room-status export (Utilities)")
	fmt.Fprintln(w, "  update list | check|post [--dry-run] <action> [file.csv]  Update OPERA Cloud after the migration (remove-stamp, ...)")
	fmt.Fprintln(w, "  monitor reservations <extract> [--refresh] [--since <older>]  follow the V5 future reservations into OPERA Cloud (never posts)")
	fmt.Fprintln(w, "  monitor availability <report> [--refresh] [--from d] [--to d]  V5 availability report against OPERA Cloud (never posts)")
	fmt.Fprintln(w, "  report [--run <id> | --all]        job counts and error classes from the store, plus report.csv")
	fmt.Fprintln(w, "  audit [--run <id> | --all] [--entity <e>] [--id <V5 ID>]  the request bodies OPERA Cloud accepted, to files")
	fmt.Fprintln(w, "  resolve check <kind> <file.csv> [<extract>]   prove records made by hand in OPERA Cloud (read-only)")
	fmt.Fprintln(w, "  resolve apply --code <day code> <kind> <file.csv> [<extract>]   write them done in the job store (sends nothing)")
	fmt.Fprintln(w, "  resolve template <kind> [<extract>]   print the CSV to fill (kind: reservation, block, ar)")
	fmt.Fprintln(w, "  settings check                      check the Migration postings settings against OPERA Cloud (read-only)")
	fmt.Fprintln(w, "  store import-legacy <data.db>       take over what the old tool already created (read-only on data.db)")
	fmt.Fprintln(w, "  store export-legacy <data.db>       write oxi2ohip's records into the old tool's data.db (backup first)")
	fmt.Fprintln(w, "  emails check|fix <folder|file.xml> [--json] [--apply]  e-mails against RFC 5321/5322; fix --apply backs up and repairs (offline)")
	fmt.Fprintln(w, "  mcp                                 serve the AI agent tools over MCP on stdio (for Claude Code / Codex)")
}
