package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/license"
)

// LicenceGate opens the tool for one command (phase 30a): it checks the licence of the hotel
// whose .env is given and returns the close to run when the command ends. Only tests replace it.
var LicenceGate = func(envPath string) (license.Status, func(), error) {
	return license.Default().Open(envPath)
}

// licenceInstall checks a code and saves it in the hotel folder. Only tests replace it.
var licenceInstall = func(envPath, code string) (license.Status, error) {
	return license.Default().Install(envPath, code)
}

// licenceFree: the commands that run without a licence, so one can be entered.
var licenceFree = map[string]bool{"version": true, "license": true}

// openLicence runs the gate for cmd over every .env the line may use; each must be licensed.
// A refused licence ends the command with exitError.
func openLicence(cmd string, envs []string, stderr io.Writer) (func(), bool) {
	if licenceFree[cmd] {
		return func() {}, true
	}
	var dones []func()
	for _, env := range envs {
		st, done, err := LicenceGate(env)
		if err != nil {
			if len(envs) > 1 {
				fmt.Fprintf(stderr, "licence (%s): %v\n", env, err)
			} else {
				fmt.Fprintln(stderr, "licence:", err)
			}
			return nil, false
		}
		if w := st.Warning(); w != "" {
			fmt.Fprintln(stderr, "warning:", w)
		}
		dones = append(dones, done)
	}
	return func() {
		for _, d := range dones {
			d()
		}
	}, true
}

// licenceEnvs lists the .env files a command line may use: the one the global flags chose
// (top) and every -env/--env value on the line. The flag package stops at the first
// positional argument, so which of them the command takes is not known here; all are
// checked. A file that does not exist is left out (it opens nothing), unless none exists.
//
// One exception: a top that was not given (the default .env of the working folder) is left
// out when the command's first argument is an --env. The command's own flag set parses that
// one before anything else, so the default is never used. This is how the app starts the
// assistant's tool server (`<exe> mcp --env hotels\<H>\.env ...`): from the tool's folder,
// whose own .env has no licence, the server stopped at start.
func licenceEnvs(args []string, top string, topSet bool) []string {
	all := append([]string{top}, envValues(args)...)
	if !topSet && len(all) > 1 && startsWithEnv(args) {
		all = all[1:]
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range all {
		key := filepath.Clean(e)
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, err := os.Stat(e); err == nil {
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return []string{top}
	}
	return out
}

// startsWithEnv: args begin with -env/--env and its value.
func startsWithEnv(args []string) bool {
	if len(args) == 0 || !strings.HasPrefix(args[0], "-") {
		return false
	}
	name, _, hasValue := strings.Cut(strings.TrimLeft(args[0], "-"), "=")
	return name == "env" && (hasValue || len(args) > 1)
}

// envValues returns every -env/--env value in args, in order.
func envValues(args []string) []string {
	var envs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "env" {
			continue
		}
		if hasValue {
			envs = append(envs, value)
		} else if i+1 < len(args) {
			envs = append(envs, args[i+1])
			i++
		}
	}
	return envs
}

// runLicense:`license machine | status | install <code>|-`. The code is never printed.
func runLicense(args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("license", g, stderr)
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintln(stderr, "usage: oxi2ohip license machine | status | install <code>|-")
		return exitError
	}
	switch rest[0] {
	case "machine":
		m, err := license.MachineCode()
		if err != nil {
			fmt.Fprintln(stderr, "machine code:", err)
			return exitError
		}
		fmt.Fprintln(stdout, m)
		return exitOK
	case "status":
		st, _, err := LicenceGate(g.env)
		if err != nil {
			fmt.Fprintln(stderr, "licence:", err)
			return exitError
		}
		return printLicence(st, stdout)
	case "install":
		if len(rest) != 2 {
			fmt.Fprintln(stderr, "usage: oxi2ohip license install <code>|-   (- reads the code from stdin)")
			return exitError
		}
		code := rest[1]
		if code == "-" {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
			if err != nil {
				fmt.Fprintln(stderr, "read the code:", err)
				return exitError
			}
			code = string(b)
		}
		st, err := licenceInstall(g.env, strings.TrimSpace(code))
		if err != nil {
			fmt.Fprintln(stderr, "licence:", err)
			return exitError
		}
		return printLicence(st, stdout)
	}
	fmt.Fprintf(stderr, "unknown license command %q\n", rest[0])
	return exitError
}

func printLicence(st license.Status, stdout io.Writer) int {
	b, _ := json.MarshalIndent(st, "", "  ")
	fmt.Fprintln(stdout, string(b))
	return exitOK
}
