package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
)

const restrictionUsage = "usage: oxi2ohip restriction show <start> <end> [--rate <code>] [--block <code>]"

// restrictionShow is the output of `restriction show`. Fields are in sorted key order.
type restrictionShow struct {
	Block        string                `json:"block,omitempty"`
	BlockID      string                `json:"blockId,omitempty"`
	End          string                `json:"end"`
	Rate         string                `json:"rate,omitempty"`
	Restrictions []ohip.RestrictionHit `json:"restrictions"`
	Start        string                `json:"start"`
}

// runRestriction handles `restriction show <start> <end>` (phase 14c): it reads the hotel's
// restrictions (of one rate with --rate) or a block's (--block, found by code) from OPERA Cloud
// with the read-only transport, to read back what a post stored. Exit 1 when a block code is
// not found.
func runRestriction(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "show" {
		fmt.Fprintln(stderr, restrictionUsage)
		return exitError
	}
	fs := newFlagSet("restriction show", g, stderr)
	rate := fs.String("rate", "", "rate plan code (hotel restrictions only)")
	block := fs.String("block", "", "block code: show that block's restrictions")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	// Flags may also follow the dates.
	pos := fs.Args()
	if len(pos) >= 2 {
		if err := fs.Parse(pos[2:]); err != nil {
			return exitError
		}
		pos = pos[:2]
	}
	if len(pos) != 2 || fs.NArg() != 0 {
		fmt.Fprintln(stderr, restrictionUsage)
		return exitError
	}
	if *rate != "" && *block != "" {
		fmt.Fprintln(stderr, "restriction: --rate and --block cannot be combined")
		return exitError
	}
	for _, d := range pos {
		if _, err := time.Parse(time.DateOnly, d); err != nil {
			fmt.Fprintf(stderr, "restriction: %q is not a YYYY-MM-DD date\n", d)
			return exitError
		}
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "restriction:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out := restrictionShow{Start: pos[0], End: pos[1], Rate: strings.TrimSpace(*rate), Block: strings.TrimSpace(*block)}
	var hits []ohip.RestrictionHit
	if out.Block != "" {
		blocks, err := client.FindBlocks(ctx, out.Block)
		if err != nil {
			fmt.Fprintln(stderr, "restriction:", err)
			return exitError
		}
		if len(blocks) != 1 || blocks[0].ID == "" {
			fmt.Fprintf(stderr, "restriction: %d cloud blocks with code %s\n", len(blocks), out.Block)
			return exitProblems
		}
		out.BlockID = blocks[0].ID
		hits, err = client.GetBlockRestrictions(ctx, out.BlockID, out.Start, out.End)
		if err != nil {
			fmt.Fprintln(stderr, "restriction:", err)
			return exitError
		}
	} else if hits, err = client.GetRestrictions(ctx, out.Start, out.End, out.Rate); err != nil {
		fmt.Fprintln(stderr, "restriction:", err)
		return exitError
	}
	out.Restrictions = append([]ohip.RestrictionHit{}, hits...)
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "restriction:", err)
		return exitError
	}
	return exitOK
}
