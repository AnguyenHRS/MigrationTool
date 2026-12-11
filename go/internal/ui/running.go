package ui

import (
	"errors"
	"strings"
)

// taskNames name a running command in plain words, by its first argument.
var taskNames = map[string]string{
	"validate":    "the check of the files",
	"report":      "the report of the last post",
	"post":        "a post or dry run",
	"catalogue":   "loading the OPERA Cloud codes",
	"mapping":     "the mapping check",
	"ping":        "the connection test",
	"settings":    "the settings check",
	"monitor":     "the check of the migration",
	"utility":     "a utility",
	"update":      "an update",
	"recovering":  "the start-up check of the last post (a large hotel takes a minute)",
	"audit":       "reading the sent records",
	"resolve":     "Resolved by hand",
	"rate":        "reading a rate",
	"package":     "reading a package",
	"restriction": "reading restrictions",
}

// runningTask names the task that holds the one-task lock, "" when none. The caller holds a.mu.
func (a *App) runningTask() string {
	switch {
	case a.busy:
		first, _, _ := strings.Cut(a.busyWhat, " ")
		if n := taskNames[first]; n != "" {
			return n
		}
		return "another task"
	case a.post != nil:
		return "a post"
	}
	return ""
}

// RunningTask names the task running now, "" when none: Step 5 shows it and waits.
func (a *App) RunningTask() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.runningTask()
}

func taskRunning(task string) error {
	return errors.New("another task is running (" + task + "): try again when it is done")
}
