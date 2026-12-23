package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/report"
	"oxi2ohip/internal/store"
)

// Step 6 Verify (phase 20h, decisions.md 2026-11-07 (9), (11)): the completion gate of a hotel.
// It runs the two monitors offline on the files chosen in Reservation tracking and Availability
// balance, lists the records left out on purpose from the hotel's last posts, and decides with
// monitor.Gate. "Read back again" uses the monitors' Refresh (GETs only). "Mark migration
// complete" stores the mark in hotel.json; a later post keeps it, with a warning (user decision
// 2026-11-09).

// Completion is the mark in hotel.json.
type Completion struct {
	At       string `json:"at"`                 // RFC 3339, when it was marked
	LastPost string `json:"lastPost,omitempty"` // the last post run then
	Summary  string `json:"summary"`
}

// VerifyResult is what Step 6 shows.
type VerifyResult struct {
	// The gate (monitor.GateResult), as named fields: Wails generates no TypeScript for an
	// embedded struct's types.
	Checks              []monitor.GateCheck `json:"checks"`
	LeftOut             []monitor.LeftOut   `json:"leftOut"`
	Complete            bool                `json:"complete"`
	Extract             string              `json:"extract"` // the files the checks used ("" when not chosen)
	Report              string              `json:"report"`
	Posted              int                 `json:"posted"`             // future reservations of the extract in OPERA Cloud
	LastPost            string              `json:"lastPost,omitempty"` // RFC 3339
	Completed           *Completion         `json:"completed,omitempty"`
	PostedSinceComplete bool                `json:"postedSinceComplete"`
	Log                 []string            `json:"log"` // the monitors' log lines
	// ChildAges are the child ages adjusted or assumed of the reservations in OPERA Cloud, kept in
	// the job store by the post that created or updated each one (phase 26b, docs/child-ages.md
	// rule 5), for the hotel to check before arrival. They block nothing.
	ChildAges []ChildAgeNote `json:"childAges"`
	// Ledgers are the guest, deposit and AR ledger behind the check "Ledgers match V5" (62c).
	Ledgers []LedgerView `json:"ledgers"`
	// InHouse are the guests in house behind the check "In house matches V5" (62g).
	InHouse InHouseView `json:"inHouse"`
}

// ChildAgeNote is one reservation's child age adjusted or assumed.
type ChildAgeNote struct {
	V5ID string `json:"v5Id"`
	File string `json:"file"`
	Note string `json:"note"`
}

// Verify runs the gate offline (no cloud call).
func (a *App) Verify() (VerifyResult, error) {
	if err := a.licensed(); err != nil {
		return VerifyResult{}, err
	}
	return a.verify(false)
}

// VerifyRefresh reads OPERA Cloud again first (reservations by arrival, availability, the guests
// in house; GETs only), then runs the gate.
func (a *App) VerifyRefresh() (VerifyResult, error) {
	if err := a.licensed(); err != nil {
		return VerifyResult{}, err
	}
	return a.verify(true)
}

func (a *App) verify(refresh bool) (VerifyResult, error) {
	if err := a.hotelGuard(); err != nil {
		return VerifyResult{}, err
	}
	av := a.AvailabilityInputs()
	extract := av.Extract // one extract for both screens (phase 20o)
	r := VerifyResult{Extract: extract, Report: av.Report, Log: []string{}}
	in := monitor.GateInput{}

	if extract != "" {
		res, err := a.tracking(extract, "", refresh)
		if err != nil {
			return r, err
		}
		r.Log = append(r.Log, res.Log...)
		var t monitor.Tracking
		if res.ExitCode == cli.ExitError || json.Unmarshal(res.Output, &t) != nil {
			return r, monitorFailed("Reservation tracking", res)
		}
		in.Tracking = &t
		r.Posted = t.Summary.Posted
		in.ExtractTime = modTime(a.abs(extract))
	}
	if av.Report != "" {
		res, err := a.availability(av, refresh)
		if err != nil {
			return r, err
		}
		r.Log = append(r.Log, res.Log...)
		var out struct {
			monitor.AvailabilityResult
			Balance *monitor.Balance `json:"balance"`
		}
		if res.ExitCode == cli.ExitError || json.Unmarshal(res.Output, &out) != nil {
			return r, monitorFailed("Availability balance", res)
		}
		in.Availability, in.Balance = &out.AvailabilityResult, out.Balance
		if t := modTime(a.abs(av.Extract)); t.After(in.ExtractTime) {
			in.ExtractTime = t
		}
	}

	if refresh {
		log, err := a.refreshInHouse()
		r.Log = append(r.Log, log...)
		if err != nil {
			return r, err
		}
	}

	last := a.latestPost()
	in.LastPost = last
	if !last.IsZero() {
		r.LastPost = last.UTC().Format(time.RFC3339)
	}
	in.LeftOut, in.CombineShares, in.CancellationSync = a.leftOut()
	a.mu.Lock()
	storePath := a.abs(a.paths.Store)
	a.mu.Unlock()
	r.ChildAges = childAgesIn(storePath)
	// One read of the job store for the open steps and the ledgers; one that cannot be read fails
	// both checks (the gate then says so, it does not guess).
	jobs, ok, err := jobsIn(storePath)
	if err != nil {
		in.OpenStepsError, in.LedgersError = err.Error(), err.Error()
	} else if ok {
		in.OpenSteps = report.OpenCounts(report.OpenSteps(jobs, nil))
	}
	posts := ledgerPostsOf(jobs)
	in.Ledgers, r.Ledgers = a.ledgerStates(posts)
	var inHouse InHouseView
	in.InHouse, inHouse = a.inHouseState(last, jobs, err)
	g := monitor.Gate(in)
	r.Checks, r.LeftOut, r.Complete = g.Checks, g.LeftOut, g.Complete
	r.Ledgers = viewLedgers(r.Ledgers, g.Ledgers)
	r.InHouse = inHouseOutcome(inHouse, in.InHouse)

	a.mu.Lock()
	if a.hotel != nil {
		r.Completed = a.hotel.Completed
	}
	a.mu.Unlock()
	r.PostedSinceComplete = postedSince(r.Completed, last) || postedSince(r.Completed, lastLedgerPost(posts))
	return r, nil
}

func monitorFailed(what string, res Result) error {
	msg := what + " could not run"
	if n := len(res.Log); n > 0 {
		msg += ": " + res.Log[n-1]
	}
	return errors.New(msg)
}

func modTime(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// latestPost is when the hotel's last live post started (zero when none, or no store yet).
func (a *App) latestPost() time.Time {
	a.mu.Lock()
	path := a.abs(a.paths.Store)
	a.mu.Unlock()
	return latestPostIn(path)
}

func latestPostIn(storePath string) time.Time {
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		return time.Time{}
	}
	defer st.Close()
	run, err := st.LatestRun(context.Background(), "post")
	if err != nil {
		return time.Time{}
	}
	return run.Started
}

func postedSince(c *Completion, last time.Time) bool {
	if c == nil || last.IsZero() {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, c.At)
	return err == nil && last.After(at)
}

// leftOut lists the records the hotel's last posts (one per export folder, from Step 5) left
// out on purpose, and the post options of the newest of them (both on when the hotel has no
// post from Step 5 yet).
func (a *App) leftOut() (list []monitor.LeftOut, combine, cancel bool) {
	runs := a.postRuns()
	// An option counts as off only when a post really ran with it off (user decision
	// 2026-11-09): without a recorded post, or with an unreadable summary, nothing is left out
	// by choice, so a cancelled or unjoined reservation still blocks.
	combine, cancel = true, true
	list = []monitor.LeftOut{}
	for i, dir := range runs {
		list = append(list, leftOutOfRun(dir)...)
		if i == len(runs)-1 {
			if raw := readSummary(dir); raw != nil {
				// The summary holds shares only with Combine shares on, cancels only with
				// Cancellation sync on (orchestrator.PostSummary).
				var s map[string]json.RawMessage
				if json.Unmarshal(raw, &s) == nil {
					combine, cancel = present(s["shares"]), present(s["cancels"])
				}
			}
		}
	}
	return list, combine, cancel
}

func present(v json.RawMessage) bool { return len(v) > 0 && string(v) != "null" }

// postRuns are the hotel's last post run folders (one per export folder, from Step 5), oldest
// first.
func (a *App) postRuns() []string {
	a.mu.Lock()
	runs := make([]string, 0, len(a.lastPost))
	for _, dir := range a.lastPost {
		runs = append(runs, dir)
	}
	a.mu.Unlock()
	sort.Strings(runs) // run folders are named yyyyMMdd-HHmmss: the newest is last
	return runs
}

// childAgesIn lists the child ages adjusted or assumed kept in the job store (phase 26b): the
// notes of the version of each reservation in OPERA Cloud, whichever post created or updated it.
// No store yet: none.
func childAgesIn(storePath string) []ChildAgeNote {
	out := []ChildAgeNote{}
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		return out
	}
	defer st.Close()
	notes, err := st.ChildAgeNotes(context.Background())
	if err != nil {
		return out
	}
	for _, n := range notes {
		out = append(out, ChildAgeNote{V5ID: n.SrcID, File: n.File, Note: n.Note})
	}
	return out
}

// leftOutOfRun reads a post run folder: Ignore and UPDATE files (files.json) and the superseded
// messages and shares of 3+ legs (problems.json). Each reservation file's V5 ID comes from its
// issues.
func leftOutOfRun(dir string) []monitor.LeftOut {
	var files map[string]string
	if raw, err := os.ReadFile(filepath.Join(dir, "files.json")); err == nil {
		json.Unmarshal(raw, &files)
	}
	var issues []orchestrator.Issue
	if raw, err := os.ReadFile(filepath.Join(dir, "problems.json")); err == nil {
		json.Unmarshal(raw, &issues)
	}
	byFile := map[string][]orchestrator.Issue{}
	for _, i := range issues {
		byFile[i.File] = append(byFile[i.File], i)
	}
	out := []monitor.LeftOut{}
	seen := map[string]bool{}
	add := func(l monitor.LeftOut) {
		k := l.Kind + "\x00" + l.V5ID + "\x00" + l.File
		if !seen[k] {
			seen[k] = true
			out = append(out, l)
		}
	}
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	sort.Strings(names)
	superseded := map[string]bool{} // files listed below from their superseded warning
	for _, i := range issues {
		if orchestrator.IsSuperseded(i) {
			superseded[i.File] = true
		}
	}
	for _, f := range names {
		var kind, reason string
		switch files[f] {
		case orchestrator.FileIgnore:
			if superseded[f] {
				continue // an older message of a reservation (phase 59i): listed once, as superseded
			}
			kind, reason = monitor.LeftIgnore, "nothing in the file can be migrated (Ignore)"
		case orchestrator.FileUpdate:
			kind, reason = monitor.LeftByChoice, "changed in V5, not updated: Update changed records is No"
		default:
			continue
		}
		id := ""
		for _, i := range byFile[f] {
			if id == "" && i.SrcID != "" {
				id = i.SrcID
			}
			if kind == monitor.LeftIgnore && i.Problem != "" && !orchestrator.IsSuperseded(i) {
				reason = i.Problem
				break
			}
		}
		add(monitor.LeftOut{Kind: kind, V5ID: id, File: f, Reason: reason})
	}
	for _, i := range issues {
		switch {
		case orchestrator.IsSuperseded(i):
			add(monitor.LeftOut{Kind: monitor.LeftSuperseded, V5ID: i.SrcID, File: i.File, Reason: i.Problem})
		case orchestrator.IsShareChain(i):
			add(monitor.LeftOut{Kind: monitor.LeftShare3, V5ID: i.SrcID, File: i.File, Reason: "share of 3 or more legs (out of scope): " + i.Problem})
		}
	}
	return out
}

// MarkComplete stores "migration complete" in hotel.json. It runs the gate again (offline) and
// refuses unless every check passes; confirm is the Hotel ID typed by the user.
func (a *App) MarkComplete(confirm string) (HotelCard, error) {
	if err := a.licensed(); err != nil {
		return HotelCard{}, err
	}
	a.mu.Lock()
	h := a.hotel
	a.mu.Unlock()
	if h == nil {
		return HotelCard{}, errors.New("no hotel selected")
	}
	if !strings.EqualFold(strings.TrimSpace(confirm), h.HotelID) {
		return HotelCard{}, errors.New("type the Hotel ID " + h.HotelID + " to confirm")
	}
	r, err := a.Verify()
	if err != nil {
		return HotelCard{}, err
	}
	if !r.Complete {
		var open []string
		for _, c := range r.Checks {
			if !c.Pass {
				open = append(open, c.Label)
			}
		}
		return HotelCard{}, errors.New("the migration is not complete: " + strings.Join(open, "; "))
	}
	c := &Completion{At: time.Now().UTC().Format(time.RFC3339), LastPost: r.LastPost,
		Summary: completionSummary(r.Posted, len(r.LeftOut), r.Ledgers, r.InHouse)}
	nh, err := a.saveHotel(h.Key(), func(n *Hotel) { n.Completed = c })
	if err != nil {
		return HotelCard{}, err
	}
	return a.card(nh, nh.Key()), nil
}

// completionSummary also names each ledger that passed by a decision of the hotel (phase 62c),
// and the guests in house when the hotel said it has none or accepted differences (62g).
func completionSummary(posted, left int, ledgers []LedgerView, inHouse InHouseView) string {
	s := plural(posted, "future reservation posted", "future reservations posted")
	if left > 0 {
		s += "; " + plural(left, "record left out on purpose", "records left out on purpose")
	}
	for _, l := range ledgers {
		if l.Situation == monitor.LedgerNotUsed || l.Situation == monitor.LedgerAccepted {
			s += "; " + l.Label + ": " + l.Detail
		}
	}
	if inHouse.Situation == monitor.InHouseNone || inHouse.Situation == monitor.InHouseAccepted {
		s += "; In house: " + strings.TrimSuffix(inHouse.Detail, ".")
	}
	return s
}

func plural(n int, one, other string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + other
}
