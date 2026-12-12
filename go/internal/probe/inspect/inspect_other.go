//go:build !windows

package inspect

import (
	"errors"
	"io"
)

// Run is only available on Windows, where the OPERA client runs.
func Run(io.Writer, Options) error {
	return errors.New("probe inspect runs on Windows only, on the PC with the OPERA V5 client")
}
