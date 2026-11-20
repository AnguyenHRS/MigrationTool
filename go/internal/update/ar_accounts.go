package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"oxi2ohip/internal/arowner"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// ARAccounts creates the AR accounts of the hotel's list (phase 22d, decisions.md 2026-11-20):
// the hotel migrates only some AR accounts, some under a new number. The profile post then runs
// with setting arAccounts off; this action creates the listed accounts once their profiles are in
// OPERA Cloud. One CSV line per account: OLD_ACCOUNT_NO (the V5 AR number) and NEW_ACCOUNT_NO
// (empty = the V5 number). The account's name, email and telephones come from the cloud profile,
// as the profile post builds them (transform.ARAccountFromProfile).
//
// Each account written is told to the job store twice: the profile's AR step (so a later profile
// post with arAccounts on creates nothing) and an EntityARAccount row, V5 number -> cloud number
// and account ID with mark arList, which the AR ledger and the profile's AR step read first.
type ARAccounts struct{}

// ARAccountsCloud is what ARAccounts needs from OPERA Cloud (*ohip.Client).
type ARAccountsCloud interface {
	FindARAccounts(ctx context.Context, accountNo string) ([]ohip.ARAccount, error)
	CreateARAccount(ctx context.Context, body []byte) (string, error)
	GetProfileDetails(ctx context.Context, id string) (json.RawMessage, error)
}

const (
	arOldColumn = "OLD_ACCOUNT_NO"
	arNewColumn = "NEW_ACCOUNT_NO"
	arNoMax     = 20 // ars.json aRAccountType accountNo
)

var arColumns = []Column{
	{Name: arOldColumn, Aliases: []string{"ACCOUNT_NO", "V5_ACCOUNT_NO"}, Required: true, Example: "CO001",
		Help: "the V5 AR account number (mfARNumber of the migrated profile)"},
	{Name: arNewColumn, Example: "AR1001",
		Help: "the account number in OPERA Cloud; empty = the V5 number (at most 20 characters)"},
}

func (ARAccounts) Name() string       { return "ar-accounts" }
func (ARAccounts) Title() string      { return "Create AR accounts" }
func (ARAccounts) Group() string      { return "" } // a tab of Update OPERA Cloud
func (ARAccounts) Template() []Column { return arColumns }

func (ARAccounts) Input() Input {
	in := Input{File: true, Required: []string{arOldColumn}, Aliases: map[string]string{}}
	for _, c := range arColumns {
		in.Columns = append(in.Columns, c.Name)
		in.Aliases[c.Name] = c.Name
		for _, al := range c.Aliases {
			in.Aliases[al] = c.Name
		}
	}
	return in
}

// Validate needs the CSV lines, the hotel and the AR settings the profile post uses (also when
// arAccounts is off).
func (ARAccounts) Validate(env Env) error {
	switch {
	case env.Rows == nil:
		return errors.New("ar-accounts reads a CSV file")
	case strings.TrimSpace(env.HotelID) == "":
		return errors.New("hotel ID unknown")
	case strings.TrimSpace(env.Settings.ARAccountType) == "":
		return errors.New("setting arAccountType is not set: the type of the AR accounts")
	case strings.TrimSpace(env.Settings.ARAddressType) == "":
		return errors.New("setting arAddressType is not set: the address type the AR accounts point at")
	}
	return nil
}

// arLine is one CSV line: the V5 number and the number it gets in OPERA Cloud.
type arLine struct{ old, target string }

func (l arLine) label() string {
	if l.target == l.old {
		return l.old
	}
	return l.old + " -> " + l.target
}

// arSetup checks the env and returns the client.
func arSetup(env Env) (ARAccountsCloud, error) {
	if err := (ARAccounts{}).Validate(env); err != nil {
		return nil, err
	}
	cloud, ok := env.Cloud.(ARAccountsCloud)
	if !ok {
		return nil, errors.New("ar-accounts: the client cannot read or create AR accounts")
	}
	return cloud, nil
}

// arOffline decides every line without OPERA Cloud: Error for a line of its own problem, a V5
// number listed twice, two lines on one cloud number, or a new number that is the V5 number of
// another line; Waiting when no migrated profile carries the V5 number (or it is not in OPERA
// Cloud yet). Ready lines get their cloud profile. owners holds the line's profile.
func arOffline(env Env, ix arowner.Index) ([]utility.Result, []arLine, []arowner.Owner) {
	rows := make([]utility.Result, len(env.Rows))
	lines := make([]arLine, len(env.Rows))
	owners := make([]arowner.Owner, len(env.Rows))
	firstOld, firstTarget := map[string]int{}, map[string]int{}
	for i, row := range env.Rows {
		l := arLine{old: row.Get(arOldColumn), target: row.Get(arNewColumn)}
		if l.target == "" {
			l.target = l.old
		}
		lines[i] = l
		if l.old != "" {
			if _, dup := firstOld[l.old]; !dup {
				firstOld[l.old] = row.Line
			}
		}
		if l.target != "" {
			if _, dup := firstTarget[l.target]; !dup {
				firstTarget[l.target] = row.Line
			}
		}
	}
	for i, row := range env.Rows {
		r, l := &rows[i], lines[i]
		r.Line, r.Key, r.Target = row.Line, l.old, l.label()
		bad := func(code, format string, a ...any) {
			r.Status, r.Severity, r.Code, r.Problem = utility.Error, "error", code, fmt.Sprintf(format, a...)
		}
		switch {
		case l.old == "":
			bad("", "%s is empty", arOldColumn)
			continue
		case firstOld[l.old] != row.Line:
			bad(l.old, "V5 AR number %s is listed twice (line %d)", l.old, firstOld[l.old])
			continue
		case len([]rune(l.target)) > arNoMax:
			bad(l.target, "AR account number %s is longer than %d characters", l.target, arNoMax)
			continue
		}
		if n, other := firstOld[l.target]; other && l.target != l.old && n != row.Line {
			bad(l.target, "%s %s is the V5 number of line %d", arNewColumn, l.target, n)
			continue
		}
		if firstTarget[l.target] != row.Line {
			bad(l.target, "AR account number %s is given twice (line %d)", l.target, firstTarget[l.target])
			continue
		}
		found := ix.Owners[l.old]
		switch {
		case len(found) == 0:
			r.Status, r.Severity = utility.Waiting, transform.SeverityPending
			r.Problem = "no migrated profile carries V5 AR number " + l.old + " yet: created once its profile is posted"
			continue
		case len(found) > 1:
			var ids []string
			for _, o := range found {
				ids = append(ids, o.V5Profile)
			}
			bad(l.old, "V5 AR number %s is on V5 profiles %s", l.old, strings.Join(ids, ", "))
			continue
		case found[0].CloudProfile == "":
			r.Status, r.Severity = utility.Waiting, transform.SeverityPending
			r.Problem = "V5 profile " + found[0].V5Profile + " is not in OPERA Cloud yet: created once it is posted"
			continue
		}
		owners[i] = found[0]
		r.Profile, r.Status = found[0].CloudProfile, utility.Ready
	}
	return rows, lines, owners
}

// arAccountOn tells which account of a number belongs to the profile; other names the profile
// that holds the number instead ("" when none does).
func arAccountOn(found []ohip.ARAccount, profile string) (own *ohip.ARAccount, other string) {
	for i := range found {
		if found[i].ProfileID == profile {
			return &found[i], ""
		}
	}
	if len(found) > 0 {
		other = "another cloud profile"
		if found[0].ProfileID != "" {
			other = "cloud profile " + found[0].ProfileID
		}
	}
	return nil, other
}

// arBody builds the account of a cloud profile, read from OPERA Cloud. The problem is the line's.
func arBody(ctx context.Context, env Env, cloud ARAccountsCloud, profile, accountNo string) ([]byte, string, error) {
	raw, err := cloud.GetProfileDetails(ctx, profile)
	if err != nil {
		return nil, "", err
	}
	addr, err := ohip.AddressIDOfType(raw, env.Settings.ARAddressType)
	if err != nil {
		return nil, "", fmt.Errorf("read cloud profile %s: %w", profile, err)
	}
	if addr == "" {
		// OPERA refuses an account without one (FOF00291); nothing is sent.
		return nil, "cloud profile " + profile + " has no " + env.Settings.ARAddressType + " address: AR account not created", nil
	}
	d, err := arProfileDetails(raw)
	if err != nil {
		return nil, "", fmt.Errorf("read cloud profile %s: %w", profile, err)
	}
	body, ps := transform.ARAccountFromProfile(accountNo, d, transform.ARAccountOptions{
		HotelID: env.HotelID, Type: env.Settings.ARAccountType, ProfileID: profile, AddressID: addr,
	})
	if body == nil {
		var msgs []string
		for _, p := range ps {
			msgs = append(msgs, p.Problem)
		}
		return nil, strings.Join(msgs, "; "), nil
	}
	b, err := json.Marshal(body)
	return b, "", err
}

// arProfileDetails reads what the account takes from a cloud profile: its name (the primary
// one), emails and telephones, keeping only entries complete enough to send (hard rule 1: no
// empty code).
func arProfileDetails(raw json.RawMessage) (*transform.ProfileDetails, error) {
	var d transform.ProfileDetails
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	if d.Customer != nil && len(d.Customer.PersonName) > 1 {
		for _, n := range d.Customer.PersonName {
			if strings.EqualFold(n.NameType, "Primary") {
				d.Customer.PersonName = []transform.PersonName{n}
				break
			}
		}
	}
	if d.Emails != nil {
		var keep []transform.EmailInfo
		for _, e := range d.Emails.EmailInfo {
			if strings.TrimSpace(e.Email.EmailAddress) != "" {
				keep = append(keep, e)
			}
		}
		d.Emails.EmailInfo = keep
	}
	if d.Telephones != nil {
		var keep []transform.TelephoneInfo
		for _, t := range d.Telephones.TelephoneInfo {
			if strings.TrimSpace(t.Telephone.PhoneNumber) != "" && strings.TrimSpace(t.Telephone.PhoneTechType) != "" {
				keep = append(keep, t)
			}
		}
		d.Telephones.TelephoneInfo = keep
	}
	return &d, nil
}

// Check reads, for each Ready line, the accounts of its cloud number and of its V5 number, and
// the cloud profile: Done when the number is on this profile already, Error when it is on another
// profile, when the profile holds its V5 number while a new number is asked (the profile post
// made it) or when the account cannot be built (no AR address); else Ready.
func (ARAccounts) Check(ctx context.Context, env Env) ([]utility.Result, error) {
	cloud, err := arSetup(env)
	if err != nil {
		return nil, err
	}
	ix, err := arowner.Build(ctx, env.Store)
	if err != nil {
		return nil, err
	}
	rows, lines, _ := arOffline(env, ix)
	forEach(ctx, env.Workers(), len(rows), func(i int) {
		if rows[i].Status == utility.Ready {
			arCheckLine(ctx, env, cloud, &rows[i], lines[i])
		}
	})
	for i := range rows {
		if rows[i].Status == "" {
			rows[i].Status, rows[i].Severity, rows[i].Problem = utility.Error, "error", fmt.Sprintf("not read: %v", ctx.Err())
		}
	}
	return rows, nil
}

func arCheckLine(ctx context.Context, env Env, cloud ARAccountsCloud, r *utility.Result, l arLine) {
	bad := func(format string, a ...any) {
		r.Status, r.Severity, r.Problem = utility.Error, "error", fmt.Sprintf(format, a...)
	}
	found, err := cloud.FindARAccounts(ctx, l.target)
	if err != nil {
		bad("AR account search %s: %v", l.target, err)
		return
	}
	own, other := arAccountOn(found, r.Profile)
	switch {
	case own != nil:
		r.Status, r.Problem = utility.Done, "AR account "+l.target+" is in OPERA Cloud"
		return
	case other != "":
		bad("AR account number %s already belongs to %s", l.target, other)
		return
	}
	if l.target != l.old {
		old, err := cloud.FindARAccounts(ctx, l.old)
		if err != nil {
			bad("AR account search %s: %v", l.old, err)
			return
		}
		if own, _ := arAccountOn(old, r.Profile); own != nil {
			bad("cloud profile %s already has AR account %s (the V5 number): no second account is created", r.Profile, l.old)
			return
		}
	}
	if _, problem, err := arBody(ctx, env, cloud, r.Profile, l.target); err != nil {
		bad("%v", err)
	} else if problem != "" {
		bad("%s", problem)
	}
}

// Plan returns one postAccount per Ready line, the body built from the cloud profile (read
// again, read-only).
func (ARAccounts) Plan(env Env, rows []utility.Result) ([]Request, error) {
	cloud, err := arSetup(env)
	if err != nil {
		return nil, err
	}
	lines := arLinesByNumber(env)
	var out []Request
	for _, r := range rows {
		if r.Status != utility.Ready {
			continue
		}
		l := lines[r.Line]
		body, problem, err := arBody(context.Background(), env, cloud, r.Profile, l.target)
		if err != nil {
			return nil, err
		}
		if problem != "" {
			return nil, fmt.Errorf("line %d: %s", r.Line, problem)
		}
		out = append(out, Request{Name: l.target, Method: "POST", Operation: "postAccount",
			Path: "/ars/v1/hotels/" + env.HotelID + "/accounts", Body: body})
	}
	return out, nil
}

// arLinesByNumber maps each CSV line number to its numbers.
func arLinesByNumber(env Env) map[int]arLine {
	out := map[int]arLine{}
	for _, row := range env.Rows {
		l := arLine{old: row.Get(arOldColumn), target: row.Get(arNewColumn)}
		if l.target == "" {
			l.target = l.old
		}
		out[row.Line] = l
	}
	return out
}

// Post creates the accounts of the Ready lines (workers at once) and reads each back; a Done
// line whose jobs are still open (an answer lost earlier) gets them closed. Only store errors
// are returned: a refused call or read-back fails its line.
func (ARAccounts) Post(ctx context.Context, env Env, rows []utility.Result) (utility.Summary, error) {
	cloud, err := arSetup(env)
	if err != nil {
		return utility.Summary{}, err
	}
	if env.Store == nil {
		return summarize(rows), errors.New("ar-accounts: no job store")
	}
	ix, err := arowner.Build(ctx, env.Store)
	if err != nil {
		return summarize(rows), err
	}
	lines := arLinesByNumber(env)
	errs := make([]error, len(rows))
	forEach(ctx, env.Workers(), len(rows), func(i int) {
		r := &rows[i]
		l := lines[r.Line]
		owners := ix.Owners[l.old]
		if len(owners) != 1 || owners[0].CloudProfile != r.Profile {
			if r.Status == utility.Ready {
				r.Status, r.Severity, r.Problem = utility.Failed, "error", "the job store changed since the check: check again"
			}
			return
		}
		switch r.Status {
		case utility.Done:
			errs[i] = arCloseDone(ctx, env, cloud, r, l, owners[0])
		case utility.Ready:
			errs[i] = arPostLine(ctx, env, cloud, r, l, owners[0])
		}
	})
	return summarize(rows), errors.Join(errs...)
}

// arCloseDone records an account found in OPERA Cloud by the check, when its jobs are open.
func arCloseDone(ctx context.Context, env Env, cloud ARAccountsCloud, r *utility.Result, l arLine, o arowner.Owner) error {
	found, err := cloud.FindARAccounts(ctx, l.target)
	if err != nil {
		return nil // the next check closes them
	}
	if own, _ := arAccountOn(found, r.Profile); own != nil {
		return arRecord(ctx, env.Store, env.File, l, o, own.ID)
	}
	return nil
}

// arPostLine creates one account: the EntityARAccount job is committed inflight, with the cloud
// number and the mark, before the call; the number is searched again first (an answer lost by an
// earlier run), then created and read back.
func arPostLine(ctx context.Context, env Env, cloud ARAccountsCloud, r *utility.Result, l arLine, o arowner.Owner) error {
	st := env.Store
	j, err := st.Enqueue(ctx, store.EntityARAccount, l.old, store.StepCreate, env.File, "")
	if err == nil && j.Status == store.Done { // done before, not in OPERA Cloud any more
		j, err = st.Reopen(ctx, j, "AR account "+l.target+" not found in OPERA Cloud again")
	}
	if err == nil {
		err = st.SetConfirmation(ctx, store.EntityARAccount, l.old, l.target)
	}
	if err == nil {
		err = st.SetMark(ctx, store.EntityARAccount, l.old, store.StepCreate, store.MarkARList)
	}
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err != nil {
		return err
	}
	fail := func(definite bool, cause string) error {
		r.Status, r.Severity, r.Problem = utility.Failed, "error", cause
		if definite {
			_, err := st.Fail(ctx, j, cause)
			return err
		}
		_, err := st.Unknown(ctx, j, cause)
		return err
	}
	ctx = store.WithJob(ctx, store.EntityARAccount, l.old, store.StepCreate)
	found, err := cloud.FindARAccounts(ctx, l.target)
	if err != nil {
		return fail(false, fmt.Sprintf("AR account search %s: %v; the next check reads OPERA Cloud first", l.target, err))
	}
	if own, other := arAccountOn(found, r.Profile); own != nil {
		if _, err := st.Done(ctx, j, own.ID); err != nil {
			return err
		}
		r.Status, r.Problem = utility.Changed, ""
		return arRecord(ctx, st, env.File, l, o, own.ID)
	} else if other != "" {
		return fail(true, "AR account number "+l.target+" already belongs to "+other)
	}
	body, problem, err := arBody(ctx, env, cloud, r.Profile, l.target)
	switch {
	case err != nil:
		return fail(true, err.Error())
	case problem != "":
		return fail(true, problem)
	}
	if _, err := cloud.CreateARAccount(ctx, body); err != nil {
		if ohip.Definite(err) {
			return fail(true, err.Error())
		}
		return fail(false, "answer lost ("+err.Error()+"); the next check reads OPERA Cloud first")
	}
	back, err := cloud.FindARAccounts(ctx, l.target)
	if err != nil {
		return fail(false, fmt.Sprintf("read back failed (%v); the next check reads OPERA Cloud first", err))
	}
	own, _ := arAccountOn(back, r.Profile)
	if own == nil {
		return fail(true, "read back: AR account "+l.target+" is not on cloud profile "+r.Profile)
	}
	if _, err := st.Done(ctx, j, own.ID); err != nil {
		return err
	}
	r.Status, r.Problem = utility.Changed, ""
	return arRecord(ctx, st, env.File, l, o, own.ID)
}

// arRecord tells the job store about an account of the list in OPERA Cloud: the EntityARAccount
// row (cloud number, account ID, mark arList) and the profile's AR step, both done.
func arRecord(ctx context.Context, st *store.Store, file string, l arLine, o arowner.Owner, accountID string) error {
	if _, err := st.Enqueue(ctx, store.EntityARAccount, l.old, store.StepCreate, file, ""); err != nil {
		return err
	}
	if err := st.SetConfirmation(ctx, store.EntityARAccount, l.old, l.target); err != nil {
		return err
	}
	if err := st.SetMark(ctx, store.EntityARAccount, l.old, store.StepCreate, store.MarkARList); err != nil {
		return err
	}
	if err := closeJob(ctx, st, store.EntityARAccount, l.old, store.StepCreate, accountID); err != nil {
		return err
	}
	if err := st.Seed(ctx, store.EntityProfile, o.V5Profile, store.StepARAccount, o.File, "", accountID); err != nil {
		return err
	}
	return closeJob(ctx, st, store.EntityProfile, o.V5Profile, store.StepARAccount, accountID)
}
