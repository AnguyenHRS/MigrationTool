//go:build crashtest

package crashpoint

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Environment of a crashtest child process:
//
//	OXI2OHIP_CRASH_AT=<point>[#n]    end the process at the n-th Hit of point (default 1)
//	OXI2OHIP_STORE_FAIL=<point>[#n]  from the n-th Hit of point on, every store write fails
const (
	envCrashAt   = "OXI2OHIP_CRASH_AT"
	envStoreFail = "OXI2OHIP_STORE_FAIL"
	// ExitCode is the exit code of a process ended at a crash point.
	ExitCode = 86
)

var (
	mu      sync.Mutex
	hits    = map[string]int{}
	failing bool
)

func target(env string) (string, int) {
	v := os.Getenv(env)
	name, n, ok := strings.Cut(v, "#")
	count := 1
	if ok {
		if c, err := strconv.Atoi(n); err == nil && c > 0 {
			count = c
		}
	}
	return name, count
}

// Hit counts the point and ends the process (no deferred call runs, as with a kill) when it is
// the configured crash point.
func Hit(point string) {
	mu.Lock()
	hits[point]++
	n := hits[point]
	if name, at := target(envStoreFail); name == point && n >= at {
		failing = true
	}
	mu.Unlock()
	if name, at := target(envCrashAt); name == point && n == at {
		os.Exit(ExitCode)
	}
}

// StoreFault fails every store write once the store-fail point was reached.
func StoreFault() error {
	mu.Lock()
	defer mu.Unlock()
	if failing {
		return errors.New("disk I/O error (crashtest: store made unwritable)")
	}
	return nil
}
