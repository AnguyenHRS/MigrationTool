// Package update holds the "Update OPERA Cloud" actions: changes made to OPERA Cloud after the
// migration is finished (phase 22c), one tab each in the app. Every action checks first
// (read-only), plans its requests for a dry run, then posts and reads each record back. An
// action's input is the job store, or a CSV file the user gives (Input.File).
package update

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// Input says what an action reads besides the job store and OPERA Cloud.
type Input struct {
	File    bool     // a CSV file is required (and refused when false)
	Columns []string // the CSV columns it reads, by header name
	// Required are the columns the header must hold; nil = all of Columns.
	Required []string
	// Aliases maps another header name (upper case) to the column it stands for.
	Aliases map[string]string
}

// RequiredColumns are the columns the CSV header must hold.
func (in Input) RequiredColumns() []string {
	if in.Required != nil {
		return in.Required
	}
	return in.Columns
}

// Env is what an action works with.
type Env struct {
	// Cloud is the OPERA Cloud client (*ohip.Client in the CLI). Each action asserts the calls it
	// needs, so a new action never widens the others' fakes.
	Cloud    any
	Store    *store.Store
	Settings config.Settings
	Rows     []csvin.Row // the CSV lines, for an action with Input.File
	File     string      // the CSV file's name, kept with each job
	// Resolver maps the V5 codes of a CSV line (mapping files and catalogue, hard rule 4).
	Resolver transform.Resolver
	HotelID  string
}

// Request is one planned request of a dry run.
type Request struct {
	Name      string // part of the request file name
	Method    string
	Operation string
	Path      string
	Body      []byte
}

// Action is one update of OPERA Cloud.
type Action interface {
	Name() string  // as named on the command line
	Title() string // as shown on its tab
	Input() Input
	// Validate checks the settings and the input before any call (env.Cloud is not set yet).
	Validate(env Env) error
	// Check reads OPERA Cloud and decides each row (Ready, Done, Error); it never writes.
	Check(ctx context.Context, env Env) ([]utility.Result, error)
	// Plan returns the requests a post of the checked rows would send.
	Plan(env Env, rows []utility.Result) ([]Request, error)
	// Post sends the Ready rows and reads them back; rows get Changed or Failed.
	Post(ctx context.Context, env Env, rows []utility.Result) (utility.Summary, error)
}

// actions are the updates built so far, in tab order. A new update is one entry here plus its
// tab in the app.
var actions = []Action{RemoveStamp{}, ARAccounts{}, FieldAction{ProfileNote}, FieldAction{ProfileAddress}, FieldAction{ProfilePhone}, FieldAction{ProfilePreference}, FieldAction{ProfileRelationship}, FieldAction{ProfileNegotiatedRate}, FieldAction{ReservationComment}, FieldAction{ReservationAlert}, FieldAction{ReservationExternalReference}, FieldAction{ReservationTARecordLocator}, FieldAction{ReservationUDF}, FieldAction{ReservationFixedCharge}, FieldAction{LinkedReservation}, FieldAction{BlockNote}, FieldAction{ARType}, FieldAction{ARNote}, ReservationCheckIn{}, ReservationCancel{}, ReservationShare{}}

// Templated is an action that reads a CSV file of its own template (Update missing data,
// phase 24a): the app groups them and offers the template.
type Templated interface {
	Group() string
	Template() []Column
}

// Limit leaves at most n Ready rows to send (`update post --limit <n>`); the Ready rows after
// them become Ignore. n < 1 = no limit.
func Limit(rows []utility.Result, n int) {
	if n < 1 {
		return
	}
	seen := 0
	for i := range rows {
		if rows[i].Status != utility.Ready {
			continue
		}
		if seen++; seen > n {
			rows[i].Status, rows[i].Severity, rows[i].Problem = utility.Ignore, "warning", fmt.Sprintf("not sent: --limit %d", n)
		}
	}
}

// List returns the actions in tab order.
func List() []Action { return actions }

// Lookup returns the action of a name.
func Lookup(name string) (Action, bool) {
	for _, a := range actions {
		if a.Name() == name {
			return a, true
		}
	}
	return nil, false
}

// Names lists the action names, for messages.
func Names() []string {
	var out []string
	for _, a := range actions {
		out = append(out, a.Name())
	}
	sort.Strings(out)
	return out
}

// Workers is how many records an action reads or posts at once: the migration's setting.
func (e Env) Workers() int {
	if e.Settings.Workers < 1 {
		return 1
	}
	return e.Settings.Workers
}

// forEach runs task for 0..n-1 on at most workers goroutines. A cancelled context stops handing
// out new items; running ones finish.
func forEach(ctx context.Context, workers, n int, task func(i int)) {
	if workers < 1 {
		workers = 1
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(workers, n); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				task(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		select {
		case next <- i:
		case <-ctx.Done():
			i = n
		}
	}
	close(next)
	wg.Wait()
}

// closeJob marks an open job done when OPERA Cloud already holds the change (an answer lost by
// an earlier run).
func closeJob(ctx context.Context, st *store.Store, entity, key, step, dst string) error {
	j, ok, err := st.Get(ctx, entity, key, step)
	if err != nil || !ok || j.Status == store.Done || j.Status == store.Waiting {
		return err
	}
	if j.Status == store.Failed {
		if j, err = st.Retry(ctx, j); err != nil {
			return err
		}
	}
	if j.Status == store.Pending {
		if j, err = st.Begin(ctx, j); err != nil {
			return err
		}
	}
	_, err = st.Done(ctx, j, dst)
	return err
}

// summarize counts the outcomes of a post. A Ready row left is one the run did not reach.
func summarize(rows []utility.Result) utility.Summary {
	var s utility.Summary
	for _, r := range rows {
		switch r.Status {
		case utility.Changed:
			s.Changed++
		case utility.Failed:
			s.Failed++
		case utility.Done:
			s.Done++
		case utility.Ignore:
			s.Ignored++
		case utility.Error:
			s.Invalid++
		case utility.Ready, utility.Waiting:
			s.Waiting++
		case utility.Differs:
			s.Differs++
		}
	}
	return s
}
