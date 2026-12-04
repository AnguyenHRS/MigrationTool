package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// Update missing data (phase 24, docs/build-plan.md "Phase 24"): a CSV file per field fills a
// data field the migration left empty on a profile, reservation or block. Every field is a
// Field spec run by the one generic FieldAction:
//   - the CSV carries the V5 ID; the OPERA Cloud ID comes only from the job store (a V5 ID
//     not there waits);
//   - codes are V5 codes, resolved through the mapping files and catalogue (hard rules 1, 4);
//   - the check never reads OPERA Cloud: a line the job store says was sent is Done, the rest
//     Ready (phase 55, user 2026-12-01: only the duplicate guard reads);
//   - a field sent with POST (Guard) adds a new item at each send, so the post reads its record
//     once, just before the record's first line: the same content there = Done, another version
//     = Differs, neither sent. A field sent with PUT is never read: its value replaces OPERA
//     Cloud's, and a list item added there by hand may be added again;
//   - no read-back: OHIP's answer is the line's result; a failed line never stops the run, and
//     a locked record (ohip.Locked) is tried again after a pause.

// Column is one CSV column of a field's template. Fields in sorted key order.
type Column struct {
	Aliases  []string `json:"aliases,omitempty"`
	Example  string   `json:"example"`
	Help     string   `json:"help"`
	Mapping  string   `json:"mapping,omitempty"` // the mapping file its V5 codes go through
	Name     string   `json:"name"`
	Required bool     `json:"required"`
}

// Item is what one CSV line adds to a cloud record.
type Item struct {
	Key   string // content key: the same key in the cloud = Done; also the repeat check and the job
	Slot  string // a single-value field's name; "" for an item of a list (always added)
	Value string // the CSV's value, shown beside the cloud's for Differs
	Label string // short description for the result (never free text such as a note)
	Data  any    // what the field's Body needs
	// Group, for an item of a list: a cloud item of the same group (a fixed charge's transaction
	// code) that no line of the file for that record matches is another version of this one, so
	// the line is Differs and never added beside it (it would bill twice; nothing is deleted).
	Group string
}

// CloudItem is one item the cloud record holds.
type CloudItem struct {
	ID    string // cloud id when OPERA Cloud gives one; read-back compares by it, else by Key
	Key   string
	Slot  string
	Value string // shown beside the CSV's value for Differs
	Group string // see Item.Group
}

// Field is one kind of missing data.
type Field struct {
	Name, Title, Group string
	Entity             string   // store entity of the record the V5 ID names (store.EntityProfile)
	Columns            []Column // Columns[0] is the V5 ID
	Operation          string   // the write operation, for the dry run's request files
	// Guard: the field is sent with POST, which adds an item at each call, so the post reads the
	// record (Read) once before sending and never sends what is there (phase 55). Set on every
	// field whose request method is POST, and on a PUT field whose cloud value must never be
	// overwritten (the TA record locator, phase 57b); TestGuardIsPOST holds the list. A Guard
	// field with a Slot takes one value per record and file: a later line with another value is
	// an error, since the record is read only once before its first line.
	Guard bool
	// Parse turns a line into its item, codes resolved; an error is the line's problem and
	// code the V5 value at fault ("" when none).
	Parse func(env Env, row csvin.Row) (it Item, code string, err error)
	// Read reads the items of one cloud record. Only a Guard field's Read is called (phase 55);
	// a PUT field's Read stays as the record of what its item looks like in OPERA Cloud.
	Read func(ctx context.Context, cloud any, id string) ([]CloudItem, error)
	// Body builds the request that adds it to cloud record id.
	Body func(env Env, id string, it Item) (Request, error)
	// Send sends a request Body built.
	Send func(ctx context.Context, cloud any, id string, body []byte) error
	// SendTo, when set instead of Send, gets the whole request: for a call whose path names
	// another record than the line's (a link, a relationship; phase 24f).
	SendTo func(ctx context.Context, cloud any, id string, req Request) error
	// Resolve, when set, completes a Ready line's item with what only OPERA Cloud knows (phase
	// 24f: the profiles' types of a relationship, the reservation's currency); read-only. An error
	// is the line's problem. Called by the check, the plan and the post alike.
	Resolve func(ctx context.Context, env Env, id string, it Item) (Item, string, error)
	// Locate, when set, finds the cloud record of a line's key instead of the job store's create
	// job (phase 44: an AR account by its number). A waitError makes the line wait; another
	// error is the line's problem.
	Locate func(ctx context.Context, env Env, key string) (string, error)
}

// waitError is a Parse result for a line whose second record (the other reservation of a link,
// the other profile of a relationship) is not in the job store yet: the line waits.
type waitError struct{ msg string }

func (w waitError) Error() string { return w.msg }

// otherID finds the cloud ID of a second record named by a line; not in the job store = a
// waitError (phase 24f).
func otherID(env Env, entity, v5, column string) (string, error) {
	if env.Store == nil {
		return "", waitError{fmt.Sprintf("%s %s (%s) is not in the job store yet: sent once the migration has posted it", entity, v5, column)}
	}
	id, ok, err := env.Store.DstID(context.Background(), entity, v5)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", waitError{fmt.Sprintf("%s %s (%s) is not in the job store yet: sent once the migration has posted it", entity, v5, column)}
	}
	return id, nil
}

// FieldAction runs a Field as an Update OPERA Cloud action.
type FieldAction struct{ F Field }

func (a FieldAction) Name() string       { return a.F.Name }
func (a FieldAction) Title() string      { return a.F.Title }
func (a FieldAction) Group() string      { return a.F.Group }
func (a FieldAction) Template() []Column { return a.F.Columns }

func (a FieldAction) Input() Input {
	in := Input{File: true, Required: []string{}, Aliases: map[string]string{}}
	for _, c := range a.F.Columns {
		in.Columns = append(in.Columns, c.Name)
		if c.Required {
			in.Required = append(in.Required, c.Name)
		}
		in.Aliases[strings.ToUpper(c.Name)] = c.Name
		for _, al := range c.Aliases {
			in.Aliases[strings.ToUpper(al)] = c.Name
		}
	}
	return in
}

// Validate needs the CSV lines, the mapping and the hotel (sent in the bodies).
func (a FieldAction) Validate(env Env) error {
	switch {
	case env.Rows == nil:
		return fmt.Errorf("%s reads a CSV file", a.F.Name)
	case env.Resolver.Mapping == nil:
		return errors.New("no mapping files: the V5 codes cannot be resolved")
	case strings.TrimSpace(env.HotelID) == "":
		return errors.New("hotel ID unknown")
	}
	return nil
}

func (a FieldAction) idColumn() string { return a.F.Columns[0].Name }

// line is a CSV line with its parsed item.
type line struct {
	it Item
	ok bool // parsed without a problem
}

// lines decides every line offline and from the job store: Error (a problem of its own),
// Ignore (repeats an earlier line), Waiting (V5 ID not in the job store) or Ready with its
// cloud ID (to be read).
func (a FieldAction) lines(ctx context.Context, env Env) ([]line, []utility.Result, error) {
	ls := make([]line, len(env.Rows))
	rows := make([]utility.Result, len(env.Rows))
	seen := map[string]int{}
	slots := map[string]line{} // V5 ID + Slot of a Guard field → first line's value (see Guard)
	slotLine := map[string]int{}
	for i, row := range env.Rows {
		r := &rows[i]
		r.Line, r.Key = row.Line, row.Get(a.idColumn())
		if r.Key == "" {
			r.Status, r.Severity, r.Problem = utility.Error, "error", a.idColumn()+" is empty"
			continue
		}
		it, code, err := a.F.Parse(env, row)
		var w waitError
		if errors.As(err, &w) {
			r.Status, r.Severity, r.Problem = utility.Waiting, transform.SeverityPending, w.msg
			continue
		}
		if err != nil {
			r.Status, r.Severity, r.Code, r.Problem = utility.Error, "error", code, err.Error()
			continue
		}
		ls[i] = line{it: it, ok: true}
		r.Target = it.Label
		k := r.Key + "\x00" + it.Key
		if first, dup := seen[k]; dup {
			r.Status, r.Severity, r.Problem = utility.Ignore, "warning", fmt.Sprintf("the same as line %d", first)
			continue
		}
		seen[k] = row.Line
		if a.F.Guard && it.Slot != "" {
			sk := r.Key + "\x00" + it.Slot
			if first, dup := slots[sk]; dup && first.it.Key != it.Key {
				r.Status, r.Severity, r.Code, r.Problem = utility.Error, "error", it.Value,
					fmt.Sprintf("line %d gives another %s (%s) for the same record: one value only", slotLine[sk], it.Label, first.it.Value)
				ls[i].ok = false
				continue
			} else if !dup {
				slots[sk], slotLine[sk] = ls[i], row.Line
			}
		}
		id, ok := "", false
		if a.F.Locate != nil {
			id, err = a.F.Locate(ctx, env, r.Key)
			if errors.As(err, &w) {
				r.Status, r.Severity, r.Problem = utility.Waiting, transform.SeverityPending, w.msg
				continue
			}
			if err != nil {
				r.Status, r.Severity, r.Code, r.Problem = utility.Error, "error", r.Key, err.Error()
				continue
			}
			ok = true
		} else if env.Store != nil {
			if id, ok, err = env.Store.DstID(ctx, a.F.Entity, r.Key); err != nil {
				return nil, nil, err
			}
		}
		if !ok {
			r.Status, r.Severity, r.Problem = utility.Waiting, transform.SeverityPending,
				fmt.Sprintf("%s %s is not in the job store yet: sent once the migration has posted it", a.F.Entity, r.Key)
			continue
		}
		r.Status = utility.Ready
		setCloud(r, a.F.Entity, id)
	}
	return ls, rows, nil
}

// setCloud and cloudOf keep the cloud record ID in the column of its kind.
func setCloud(r *utility.Result, entity, id string) {
	switch entity {
	case store.EntityReservation:
		r.Reservation = id
	case store.EntityBlock:
		r.Block = id
	case store.EntityARAccount:
		r.Account = id
	default:
		r.Profile = id
	}
}

func cloudOf(r utility.Result, entity string) string {
	switch entity {
	case store.EntityReservation:
		return r.Reservation
	case store.EntityBlock:
		return r.Block
	case store.EntityARAccount:
		return r.Account
	}
	return r.Profile
}

// decide compares a line's item with the cloud record's items. claimed holds the keys of every
// line of the file for the same record: a cloud item of the item's Group that one of them
// matches is that line's, not another version of this one.
func decide(it Item, have []CloudItem, claimed map[string]bool) (status, cloud string) {
	for _, h := range have {
		if h.Key == it.Key {
			return utility.Done, ""
		}
	}
	if it.Group != "" {
		for _, h := range have {
			if h.Group == it.Group && !claimed[h.Key] {
				return utility.Differs, h.Value
			}
		}
	}
	if it.Slot != "" {
		for _, h := range have {
			if h.Slot == it.Slot && h.Value != "" {
				return utility.Differs, h.Value
			}
		}
	}
	return utility.Ready, ""
}

// Check decides the lines without reading OPERA Cloud for duplicates (phase 55): a line whose
// job is done was sent by an earlier run (Done); a list item of a PUT field whose answer was
// lost is an error (a resend could add it twice: checked by hand); the rest is Ready. A Guard
// field's Done and Differs are found by the post's read. A field's Resolve (the reservation's
// currency, the profiles' types) still runs: it completes the body, it does not compare.
func (a FieldAction) Check(ctx context.Context, env Env) ([]utility.Result, error) {
	if err := a.Validate(env); err != nil {
		return nil, err
	}
	ls, rows, err := a.lines(ctx, env)
	if err != nil {
		return nil, err
	}
	if a.F.Resolve != nil {
		for i := range rows {
			r := &rows[i]
			if r.Status != utility.Ready {
				continue
			}
			it, code, err := a.F.Resolve(ctx, env, cloudOf(*r, a.F.Entity), ls[i].it)
			if err != nil {
				r.Status, r.Severity, r.Code, r.Problem = utility.Error, "error", code, err.Error()
				continue
			}
			ls[i].it, r.Target = it, it.Label
		}
	}
	if env.Store == nil {
		return rows, nil
	}
	for i := range rows {
		r := &rows[i]
		if r.Status != utility.Ready {
			continue
		}
		j, ok, err := env.Store.Get(ctx, store.EntityMissingData, jobKey(r.Key, ls[i].it), a.F.Name)
		if err != nil {
			return nil, err
		}
		switch {
		case !ok:
		case j.Status == store.Done:
			r.Status, r.Problem = utility.Done, "sent by an earlier run"
		case j.Status == store.Inflight && a.lostListItem(ls[i].it):
			r.Status, r.Severity, r.Problem = utility.Error, "error", lostAnswer(j.LastError)
		}
	}
	return rows, nil
}

// lostListItem: a PUT field's list item (a note, a comment) whose answer was lost is not sent
// again, since OPERA Cloud may hold it already and nothing reads it. A single value (a UDF) is
// sent again: the same value twice changes nothing. A Guard field's read settles it.
func (a FieldAction) lostListItem(it Item) bool { return !a.F.Guard && it.Slot == "" }

func lostAnswer(cause string) string {
	return "answer lost on an earlier run (" + cause + "): not sent again, it may be in OPERA Cloud already; check it there, then remove the line"
}

// byCloud groups the Ready row indexes by cloud record, in line order.
func (a FieldAction) byCloud(rows []utility.Result) (ids []string, groups map[string][]int) {
	groups = map[string][]int{}
	for i, r := range rows {
		if r.Status != utility.Ready {
			continue
		}
		id := cloudOf(r, a.F.Entity)
		if _, ok := groups[id]; !ok {
			ids = append(ids, id)
		}
		groups[id] = append(groups[id], i)
	}
	return ids, groups
}

// items parses the lines again for Plan and Post (the interface hands them the results only);
// parsing is pure, so it gives what the check saw, and a field's Resolve completes the Ready
// and Done lines again. A line Resolve now refuses is left out (Plan and Post report it). Keyed
// by CSV line.
func (a FieldAction) items(ctx context.Context, env Env, rows []utility.Result) map[int]Item {
	status := map[int]utility.Result{}
	for _, r := range rows {
		status[r.Line] = r
	}
	out := map[int]Item{}
	for _, row := range env.Rows {
		it, _, err := a.F.Parse(env, row)
		if err != nil {
			continue
		}
		if r := status[row.Line]; a.F.Resolve != nil && (r.Status == utility.Ready || r.Status == utility.Done) {
			if it, _, err = a.F.Resolve(ctx, env, cloudOf(r, a.F.Entity), it); err != nil {
				continue
			}
		}
		out[row.Line] = it
	}
	return out
}

// Plan returns one request per Ready line, in line order.
func (a FieldAction) Plan(env Env, rows []utility.Result) ([]Request, error) {
	if err := a.Validate(env); err != nil {
		return nil, err
	}
	its := a.items(context.Background(), env, rows)
	var out []Request
	for _, r := range rows {
		if r.Status != utility.Ready {
			continue
		}
		it, ok := its[r.Line]
		if !ok {
			return nil, fmt.Errorf("line %d: not ready any more, check again", r.Line)
		}
		req, err := a.F.Body(env, cloudOf(r, a.F.Entity), it)
		if err != nil {
			return nil, err
		}
		req.Name = fmt.Sprintf("%s-line%d", cloudOf(r, a.F.Entity), r.Line)
		out = append(out, req)
	}
	return out, nil
}

// jobKey is the line's job: one per V5 ID and content, so the same line in a later file is
// the same job.
func jobKey(v5 string, it Item) string {
	sum := sha256.Sum256([]byte(it.Key))
	return v5 + "|" + hex.EncodeToString(sum[:8])
}

// Post sends the Ready lines, one job each (entity missingData, step the field), the lines of
// one cloud record one after another and the records with the migration's workers. A Guard
// field's record is read once, before its first line (decide: Done and Differs are not sent).
// OHIP's answer is the line's result: no read-back, and a failed line never stops the run (phase
// 55). Only a job store error stops it. A Done line whose job is still open is closed.
func (a FieldAction) Post(ctx context.Context, env Env, rows []utility.Result) (utility.Summary, error) {
	if err := a.Validate(env); err != nil {
		return utility.Summary{}, err
	}
	if env.Store == nil {
		return utility.Summary{}, errors.New("no job store")
	}
	its := a.items(ctx, env, rows)
	for i, r := range rows {
		if _, ok := its[r.Line]; !ok && r.Status == utility.Ready {
			rows[i].Status, rows[i].Severity, rows[i].Problem = utility.Error, "error", "not ready any more: check again"
		}
	}
	for _, r := range rows {
		if r.Status == utility.Done && cloudOf(r, a.F.Entity) != "" {
			if err := closeJob(ctx, env.Store, store.EntityMissingData, jobKey(r.Key, its[r.Line]), a.F.Name, cloudOf(r, a.F.Entity)); err != nil {
				return summarize(rows), err
			}
		}
	}
	ids, groups := a.byCloud(rows)
	dispatch, stop := context.WithCancel(ctx) // a store error stops handing out records
	defer stop()
	// The lines of each record in the file: a cloud item one of them matches is that line's,
	// not another version of a Guard line (see decide).
	claimed := map[string]map[string]bool{}
	for _, r := range rows {
		if it, ok := its[r.Line]; ok && (r.Status == utility.Ready || r.Status == utility.Done) {
			id := cloudOf(r, a.F.Entity)
			if claimed[id] == nil {
				claimed[id] = map[string]bool{}
			}
			claimed[id][it.Key] = true
		}
	}
	errs := make([]error, len(ids))
	forEach(dispatch, env.Workers(), len(ids), func(n int) {
		id := ids[n]
		var have []CloudItem
		if a.F.Guard {
			var err error
			if have, err = a.F.Read(ctx, env.Cloud, id); err != nil {
				for _, i := range groups[id] {
					rows[i].Status, rows[i].Severity, rows[i].Problem = utility.Failed, "error",
						fmt.Sprintf("read %s %s before sending: %v", a.F.Entity, id, err)
				}
				return
			}
		}
		for _, i := range groups[id] {
			if err := a.postLine(ctx, env, &rows[i], its[rows[i].Line], id, have, claimed[id]); err != nil {
				errs[n] = err
				stop()
				return
			}
		}
	})
	err := errors.Join(errs...)
	for i := range rows {
		if rows[i].Status == utility.Ready && err != nil {
			rows[i].Problem = "not sent: the run stopped at a job store error"
		}
	}
	return summarize(rows), err
}

// postLine sends one line and keeps OHIP's answer as its result. have: the record's items read
// before (Guard fields only); claimed: the keys of the file's lines for this record. err is only
// a job store error.
func (a FieldAction) postLine(ctx context.Context, env Env, r *utility.Result, it Item, id string, have []CloudItem, claimed map[string]bool) error {
	st := env.Store
	j, err := st.Enqueue(ctx, store.EntityMissingData, jobKey(r.Key, it), a.F.Name, filepath.Base(env.File), "")
	if err != nil {
		return err
	}
	if j.Status == store.Done {
		r.Status, r.Problem = utility.Done, "sent by an earlier run"
		return nil
	}
	fail := func(definite bool, cause string) error {
		r.Status, r.Severity, r.Problem = utility.Failed, "error", cause
		if j.Status != store.Inflight {
			return nil // nothing sent: the job stays pending
		}
		if definite {
			_, err = st.Fail(ctx, j, cause)
		} else {
			_, err = st.Unknown(ctx, j, cause)
		}
		return err
	}
	if a.F.Guard {
		switch status, cloud := decide(it, have, claimed); status {
		case utility.Done:
			r.Status, r.Problem = utility.Done, "already in OPERA Cloud"
			if j, err = st.Begin(ctx, j); err == nil {
				_, err = st.Done(ctx, j, id)
			}
			return err
		case utility.Differs:
			r.Status, r.Cloud, r.Severity, r.Code, r.Problem = utility.Differs, cloud, "error", it.Value,
				"OPERA Cloud holds another version: not sent (it would be added beside it), fix it by hand"
			return nil
		}
	}
	req, err := a.F.Body(env, id, it)
	if err != nil {
		return fail(true, err.Error())
	}
	if j, err = st.Begin(ctx, j); err != nil {
		return err
	}
	// Every action here adds missing data: a lost answer is not repeated by Retry (phase 32l).
	jctx := ohip.NoRepeat(store.WithJob(ctx, store.EntityMissingData, j.SrcID, a.F.Name))
	sendErr := sendUnlocked(ctx, func() error {
		if a.F.SendTo != nil {
			return a.F.SendTo(jctx, env.Cloud, id, req)
		}
		return a.F.Send(jctx, env.Cloud, id, req.Body)
	})
	if sendErr != nil {
		if ohip.Definite(sendErr) {
			return fail(true, sendErr.Error())
		}
		next := "the next post sends it again"
		if a.lostListItem(it) {
			next = "not sent again: check it in OPERA Cloud"
		} else if a.F.Guard {
			next = "the next post reads OPERA Cloud first"
		}
		return fail(false, "answer lost ("+sendErr.Error()+"); "+next)
	}
	if _, err = st.Done(ctx, j, id); err != nil {
		return err
	}
	r.Status, r.Severity, r.Problem = utility.Changed, "", ""
	return nil
}

// lockDelays are the pauses before a locked write is tried again: the orchestrator's verify
// delays (5 s, 20 s). Tests set them to zero.
var lockDelays = []time.Duration{5 * time.Second, 20 * time.Second}

// sendUnlocked sends, and sends again after a pause while OPERA answers that the record is
// locked (ohip.Locked: another call is changing it; nothing was changed). The last answer is
// returned.
func sendUnlocked(ctx context.Context, send func() error) error {
	return ohip.RetryLocked(ctx, lockDelays, send)
}
