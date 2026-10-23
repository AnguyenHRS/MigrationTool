// Command oxi2ohip migrates OPERA V5 OXI XML exports to OPERA Cloud through OHIP (see
// internal/cli and ../docs/cli-contract.md).
package main

import (
	"context"
	"os"
	"os/signal"

	"oxi2ohip/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
