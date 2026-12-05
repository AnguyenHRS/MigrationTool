package ui

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/progress"
)

// TestCheckBands: each kind of check splits the whole bar between its parts, in run order.
func TestCheckBands(t *testing.T) {
	cases := []struct {
		name              string
		offline, snapshot bool
		order             []string
	}{
		{"offline", true, false, []string{progress.Files}},
		{"snapshot", false, true, []string{progress.Files, progress.Cloud, progress.Shifts}},
		{"live", false, false, []string{progress.Lists, progress.Files, progress.Cloud, progress.Shifts}},
	}
	for _, c := range cases {
		b := checkBands(c.offline, c.snapshot)
		at := 0
		for _, part := range c.order {
			if b[part].from != at || b[part].to <= at {
				t.Errorf("%s: %s is %v, after %d", c.name, part, b[part], at)
			}
			at = b[part].to
		}
		if at != 100 || len(b) != len(c.order) {
			t.Errorf("%s: bands %v", c.name, b)
		}
	}
}

// TestValidateProgress (phase 20w): Validate turns the steps the run reports into "check"
// events whose percent only rises, is above 0 after the first file, stays below 100 until the
// result is back and ends at 100; offline the files fill the bar; a snapshot has no lists part;
// a check that could not run sends no 100.
func TestValidateProgress(t *testing.T) {
	steps := []struct {
		part        string
		done, total int
	}{
		{progress.Lists, 1, 2}, {progress.Lists, 2, 2},
		{progress.Files, 1, 3}, {progress.Files, 2, 3}, {progress.Files, 3, 3},
		{progress.Cloud, 1, 4}, {progress.Cloud, 2, 4}, {progress.Cloud, 3, 4}, {progress.Cloud, 4, 4},
	}
	cases := []struct {
		name     string
		offline  bool
		snapshot bool
		fail     bool
		parts    []string // the parts of the events, in order
		afterOne int      // percent after the first file
	}{
		{"offline", true, false, false, []string{progress.Files}, 33},
		{"online live", false, false, false, []string{progress.Lists, progress.Files, progress.Cloud}, 33},
		{"online snapshot", false, true, false, []string{progress.Files, progress.Cloud}, 20},
		{"no connection", false, false, true, []string{progress.Lists}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, f, _ := testApp(t)
			if c.snapshot {
				a.paths.Catalogue = "snapshot"
				writeEmptySnapshot(a.abs("snapshot"))
				stampLists(a.abs("snapshot"), time.Now()) // a fresh copy: the check loads no lists
			}
			var events []CheckEvent
			a.Emit = func(ev string, d any) {
				if ev == "check" {
					events = append(events, d.(CheckEvent))
				}
			}
			var during []CheckEvent
			a.run = func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
				for _, s := range steps {
					if c.offline && s.part != progress.Files || c.snapshot && s.part == progress.Lists {
						continue // what the real validate reports in that mode
					}
					progress.Report(ctx, s.part, s.done, s.total)
					if c.fail {
						return cli.ExitError // the connection fails after the first list
					}
				}
				during = slices.Clone(events)
				return f.run(ctx, args, stdout, stderr)
			}
			if _, err := a.Validate("in", c.offline, false, false); err != nil {
				t.Fatal(err)
			}

			if len(events) == 0 || events[0].Percent != 0 {
				t.Fatalf("no start event: %v", events)
			}
			var parts []string
			for i, e := range events[1:] {
				if e.Percent <= events[i].Percent {
					t.Errorf("percent went from %d to %d", events[i].Percent, e.Percent)
				}
				if e.Part != "" && (len(parts) == 0 || parts[len(parts)-1] != e.Part) {
					parts = append(parts, e.Part)
				}
			}
			if !slices.Equal(parts, c.parts) {
				t.Errorf("parts %v, want %v", parts, c.parts)
			}
			for _, e := range during {
				if e.Percent >= 100 {
					t.Errorf("100 before the result: %v", during)
				}
			}
			end := events[len(events)-1].Percent
			if c.fail != (end != 100) {
				t.Errorf("last percent %d (failed %v)", end, c.fail)
			}
			if c.fail {
				return
			}
			for _, e := range events {
				if e.Part == progress.Files && e.Done == 1 && e.Percent != c.afterOne {
					t.Errorf("after the first file %d%%, want %d", e.Percent, c.afterOne)
				}
			}
		})
	}
}

// TestValidateStopBetweenCommands: a Stop pressed while the lists load ends the whole check;
// the validate command after the lists does not start.
func TestValidateStopBetweenCommands(t *testing.T) {
	a, _, _ := testApp(t)
	var calls [][]string
	a.run = func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		calls = append(calls, args)
		a.Cancel() // the user's Stop, while the lists command runs
		return cli.ExitOK
	}
	r, err := a.Validate("in", false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || !slices.Contains(calls[0], "catalogue") {
		t.Fatalf("want only the lists command, got %v", calls)
	}
	if r.ExitCode != cli.ExitError {
		t.Errorf("a stopped check is not a result: exit %d", r.ExitCode)
	}
}

// TestCheckEnd: the app log tells a done, stopped or failed Check part apart, with its time.
func TestCheckEnd(t *testing.T) {
	took := 6*time.Minute + 16504*time.Millisecond
	cases := []struct {
		offline, stopped bool
		r                Result
		err              error
		want             string
	}{
		{true, false, Result{ExitCode: cli.ExitOK}, nil, "check: offline ended, done, after 6m16.504s"},
		{false, false, Result{ExitCode: 1}, nil, "check: online ended, done, problems found, after 6m16.504s"},
		{true, true, Result{ExitCode: cli.ExitError}, nil, "check: offline ended, stopped, after 6m16.504s"},
		{true, false, Result{ExitCode: cli.ExitError}, nil, "check: offline ended, failed (exit 2, see the Check screen), after 6m16.504s"},
		{false, false, Result{}, errors.New("another task is running"), "check: online ended, failed: another task is running, after 6m16.504s"},
	}
	for _, c := range cases {
		if got := checkEnd(c.offline, c.r, c.err, c.stopped, took); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
