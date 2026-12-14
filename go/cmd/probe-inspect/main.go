// Command probe-inspect is `probe inspect` on its own, small enough to build for 32-bit Windows
// (GOARCH=386), the bitness of the Java runtime of many OPERA V5 clients; the full probe cannot
// be built for 386 (a spreadsheet library it uses needs 64-bit). Look only: it prints what the
// Java Access Bridge sees and never types or clicks.
package main

import (
	"flag"
	"fmt"
	"os"

	"oxi2ohip/internal/probe/inspect"
)

func main() {
	o := inspect.Options{}
	flag.StringVar(&o.Title, "title", "", "part of the OPERA window title to inspect; empty lists the Java windows")
	flag.IntVar(&o.MaxDepth, "depth", 12, "deepest level printed")
	flag.IntVar(&o.MaxNodes, "max", 3000, "most elements printed")
	flag.Parse()
	if err := inspect.Run(os.Stdout, o); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
