//go:build !crashtest

// Package crashpoint marks the places where the crash-test harness (internal/crashtest, build
// tag crashtest) kills the process or makes the job store fail. In a normal build every
// function here does nothing and is inlined away.
package crashpoint

// Hit marks a crash point; a crashtest build may end the process here.
func Hit(string) {}

// StoreFault is the error a crashtest build returns for a store write once the job store is
// made unwritable; nil in a normal build.
func StoreFault() error { return nil }
