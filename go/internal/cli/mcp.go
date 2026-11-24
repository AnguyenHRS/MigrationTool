package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"oxi2ohip/internal/agent/cloudread"
	"oxi2ohip/internal/agent/mcp"
	"oxi2ohip/internal/agent/tools"
	"oxi2ohip/internal/store"
)

// runMCP handles `mcp`: serve the agent tools over the Model Context Protocol on stdin/stdout
// for a Claude Code or Codex on the same PC (phase 10). The tools run the other commands
// in-process with this command's global flags; their output is masked. Logs go to stderr only:
// stdout carries the protocol.
func runMCP(ctx context.Context, args []string, g *globals, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlagSet("mcp", g, stderr)
	export := fs.String("export", "", "the export folder chosen in the app (shown by app_status)")
	out := fs.String("out", "", "the conversation's folder, where save_file writes (empty: saving is off)")
	xmlAccess := fs.Bool("xml-access", false, "offer read_xml and propose_xml_change (the app passes it once XML access is unlocked)")
	xmlFull := fs.Bool("xml-full", false, "with --xml-access: the XML tools show and may change personal fields, never card data (phase 37g)")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "mcp:", err)
		return exitError
	}
	env := toolEnv(root, *g)
	env.ExportFolder, env.OutDir, env.XMLAccess = *export, *out, *xmlAccess
	env.XMLFullAccess = *xmlAccess && *xmlFull
	// OPERA Cloud reads (phase 10d) through Claude Code or Codex: UAT only, whatever the .env
	// says. CLAUDE.md rule 10: Claude Code never sends a request to production.
	env.Cloud = cloudread.New(cloudread.Options{EnvFile: env.EnvFile, AllowProduction: false, LogDir: *out})
	if err := mcp.Serve(ctx, stdin, stdout, env, version); err != nil {
		fmt.Fprintln(stderr, "mcp:", err)
		return exitError
	}
	return exitOK
}

// toolEnv is the agent tools' view of a set of global flags.
func toolEnv(root string, g globals) tools.Env {
	abs := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(root, p)
	}
	global := []string{"--env", abs(g.env), "--settings", abs(g.settings), "--mapping", abs(g.mapping), "--store", abs(g.store)}
	// The default token file may be absent (UAT has none). Named as an absolute path it would
	// count as given with --tokens, which must exist, and every tool reading an export failed
	// with "open ...\tokens.csv". So it is passed only when it exists or was named explicitly.
	if _, err := os.Stat(abs(g.tokens)); err == nil || g.tokens != defaultTokens {
		global = append(global, "--tokens", abs(g.tokens))
	}
	if g.catalogue != "" {
		global = append(global, "--catalogue", abs(g.catalogue))
	}
	return tools.Env{
		Root: root, MappingDir: abs(g.mapping), CatalogueDir: abs(g.catalogue), RunsDir: store.RunsDir(abs(g.store)),
		EnvFile: abs(g.env), StorePath: abs(g.store),
		Run: func(ctx context.Context, args []string) ([]byte, string, int) {
			var out, errb bytes.Buffer
			code := run(ctx, append(append([]string{}, global...), args...), &out, &errb)
			return out.Bytes(), errb.String(), code
		},
	}
}
