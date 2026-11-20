// Command licgen makes V5OC licence codes (phase 30b). It is for the licence issuer only and
// is never shipped with the tool.
//
//	licgen keygen                       make the key pair (once; never replaces a key)
//	licgen pubkey                       print the public key to build into the app
//	licgen issue --hotel H --machine M --from YYYY-MM-DD --to YYYY-MM-DD [--customer C]
//	licgen verify <code>|-              show what a code grants
//	licgen list                         the codes issued so far
//
// Every command takes --dir (default LICGEN_DIR or %USERPROFILE%\.v5oc-license).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"oxi2ohip/internal/license"
	"oxi2ohip/licgen/issuer"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	def, err := issuer.DefaultDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet("licgen "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", def, "key folder (private.key, public.key, issued.csv)")
	var req issuer.Request
	if cmd == "issue" {
		fs.StringVar(&req.Hotel, "hotel", "", "OPERA Cloud hotel code (OHIP_HOTEL_ID)")
		fs.StringVar(&req.Machine, "machine", "", "machine code from the tool's Connect screen")
		fs.StringVar(&req.From, "from", time.Now().Format(license.DateFormat), "first day, YYYY-MM-DD")
		fs.StringVar(&req.To, "to", "", "last day, YYYY-MM-DD")
		fs.StringVar(&req.Customer, "customer", "", "customer name, shown in the tool")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	switch cmd {
	case "keygen":
		pub, err := issuer.Keygen(*dir)
		if err != nil {
			fmt.Fprintln(stderr, "keygen:", err)
			return 2
		}
		fmt.Fprintf(stderr, "key pair written to %s; keep %s secret and backed up\n", *dir, issuer.PrivateFile)
		fmt.Fprintln(stdout, pub)
		return 0
	case "pubkey":
		pub, err := issuer.PublicKey(*dir)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		fmt.Fprintf(stdout, "%x\n", []byte(pub))
		return 0
	case "issue":
		out, err := issuer.Issue(*dir, req, time.Now())
		if err != nil {
			fmt.Fprintln(stderr, "issue:", err)
			return 2
		}
		fmt.Fprintf(stderr, "%s: hotel %s, machine %s, %s to %s\n", out.ID, out.Hotel, out.Machine, out.From, out.To)
		warnAppKey(*dir, stderr)
		fmt.Fprintln(stdout, out.Code) // alone on stdout, so it can be piped or copied
		return 0
	case "verify":
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: licgen verify <code>|-")
			return 2
		}
		code := fs.Arg(0)
		if code == "-" {
			b, err := io.ReadAll(io.LimitReader(stdin, 64<<10))
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			code = string(b)
		}
		l, err := issuer.Verify(*dir, strings.TrimSpace(code))
		if err != nil {
			fmt.Fprintln(stderr, "verify:", err)
			return 1
		}
		b, _ := json.MarshalIndent(l, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	case "list":
		rows, err := issuer.List(*dir)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		for _, r := range rows {
			fmt.Fprintf(stdout, "%s  %s  %-8s %s  %s..%s  %s\n", r.ID, r.Issued, r.Hotel, r.Machine, r.From, r.To, r.Customer)
		}
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n", cmd)
	usage(stderr)
	return 2
}

// warnAppKey: a code from a key the app was not built with is refused by that app.
func warnAppKey(dir string, stderr io.Writer) {
	switch issuer.AppKey(dir) {
	case "none":
		fmt.Fprintln(stderr, "warning: the tool built from this source has no public key yet; put `licgen pubkey` into go/internal/license/pubkey.go")
	case "other":
		fmt.Fprintln(stderr, "warning: the tool built from this source has another public key; it will refuse this code")
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: licgen keygen | pubkey | issue --hotel H --machine M --from D --to D [--customer C] | verify <code>|- | list   [--dir folder]")
}
