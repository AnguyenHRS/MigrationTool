// Command oxi2ohip migrates OPERA V5 OXI XML exports to OPERA Cloud through OHIP (see
// internal/cli and ../docs/cli-contract.md).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"oxi2ohip/internal/cli"
)

func main() {
	// First Ctrl+C, SIGTERM or console close during a live post stops it after the current
	// records; a second one cancels (phase 32b, cli.WithSignals).
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	ctx, release := cli.WithSignals(context.Background(), sigs, os.Stderr)
	code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	signal.Stop(sigs)
	release()
	os.Exit(code)
}
