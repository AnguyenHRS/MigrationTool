package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// RemoveStamp removes the V5 ID stamp (setting v5IdKeywordType, phase 22b) from the migrated
// profiles (phase 22c). Its input is the job store: every profile created or matched.
type RemoveStamp struct{}

// StampCloud is what RemoveStamp needs from OPERA Cloud (*ohip.Client).
type StampCloud interface {
	ProfileKeywords(ctx context.Context, profileID string) ([]ohip.KeywordKey, error)
	RemoveProfileKeywords(ctx context.Context, profileID string, body []byte) error
}

func (RemoveStamp) Name() string  { return "remove-stamp" }
func (RemoveStamp) Title() string { return "Remove V5 ID keywords" }
func (RemoveStamp) Input() Input  { return Input{} }

// stampFile is the jobs' source in the store: there is no export file.
const stampFile = "job store"

// Validate needs the stamp type and the job store.
func (RemoveStamp) Validate(env Env) error {
	if t := env.Settings.V5IDKeywordType; t == nil || *t == "" {
		return errors.New("setting v5IdKeywordType is not set: there is no V5 ID stamp to remove")
	}
	if env.Store == nil {
		return errors.New("no job store: there are no migrated profiles")
	}
	return nil
}

func stampSetup(env Env) (string, StampCloud, error) {
	if err := (RemoveStamp{}).Validate(env); err != nil {
		return "", nil, err
	}
	cloud, ok := env.Cloud.(StampCloud)
	if !ok {
		return "", nil, errors.New("remove-stamp: the client cannot read or change profile keywords")
	}
	return *env.Settings.V5IDKeywordType, cloud, nil
}

// Check lists the done profile create jobs (one row per V5 profile, sorted by V5 ID; Key = V5
// profile ID, Profile = cloud profile ID, Target = "<type>=<V5 ID>") and reads each cloud
// profile's keywords once: Ready when it holds {stamp type, V5 ID}, Done when not, Error when the
// read is refused. Keywords of other types, and stamp-type keywords with another value, are
// never touched.
func (RemoveStamp) Check(ctx context.Context, env Env) ([]utility.Result, error) {
	stampType, cloud, err := stampSetup(env)
	if err != nil {
		return nil, err
	}
	jobs, err := env.Store.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	rows := stampProfiles(jobs, stampType)
	ids, groups := byProfile(rows, "")
	forEach(ctx, env.Workers(), len(ids), func(n int) {
		id := ids[n]
		ks, err := cloud.ProfileKeywords(ctx, id)
		for _, i := range groups[id] {
			r := &rows[i]
			switch {
			case err != nil:
				r.Status, r.Severity, r.Problem = utility.Error, "error", fmt.Sprintf("read keywords of cloud profile %s: %v", id, err)
			case holds(ks, stampType, r.Key):
				r.Status = utility.Ready
			default:
				r.Status, r.Problem = utility.Done, "no stamp in OPERA Cloud"
			}
		}
	})
	for i := range rows {
		if rows[i].Status == "" { // the run was stopped before this profile was read
			rows[i].Status, rows[i].Severity, rows[i].Problem = utility.Error, "error", fmt.Sprintf("not read: %v", ctx.Err())
		}
	}
	return rows, nil
}

// Plan returns one removal putProfile per cloud profile with Ready rows, in order; two V5
// profiles matched to one cloud profile (22a) share it.
func (RemoveStamp) Plan(env Env, rows []utility.Result) ([]Request, error) {
	if err := (RemoveStamp{}).Validate(env); err != nil {
		return nil, err
	}
	stampType := *env.Settings.V5IDKeywordType
	ids, groups := byProfile(rows, utility.Ready)
	var out []Request
	for _, id := range ids {
		b, err := removalBody(rows, groups[id], id, stampType)
		if err != nil {
			return nil, err
		}
		out = append(out, Request{Name: id, Method: "PUT", Operation: "putProfile", Path: "/crm/v1/profiles/" + id, Body: b})
	}
	return out, nil
}

// Post sends the removals (workers at once) and reads each profile back: a stamp still there is
// Failed. One job per V5 profile (entity stampRemoval, step remove, DstID the cloud profile),
// committed inflight before the call; a lost answer leaves it inflight and the next check reads
// OPERA Cloud first. A Done row whose job is still open (an answer lost earlier) is closed.
func (RemoveStamp) Post(ctx context.Context, env Env, rows []utility.Result) (utility.Summary, error) {
	stampType, cloud, err := stampSetup(env)
	if err != nil {
		return utility.Summary{}, err
	}
	st := env.Store
	for _, r := range rows {
		if r.Status == utility.Done {
			if err := closeJob(ctx, st, store.EntityStampRemoval, r.Key, store.StepRemove, r.Profile); err != nil {
				return summarize(rows), err
			}
		}
	}
	ids, groups := byProfile(rows, utility.Ready)
	errs := make([]error, len(ids))
	forEach(ctx, env.Workers(), len(ids), func(n int) {
		errs[n] = postStamp(ctx, cloud, st, rows, groups[ids[n]], ids[n], stampType)
	})
	return summarize(rows), errors.Join(errs...)
}

// stampProfiles lists the migrated profiles of the job store: the profile create jobs that are
// done (created, or matched to a cloud profile).
func stampProfiles(jobs []store.Job, stampType string) []utility.Result {
	var out []utility.Result
	for _, j := range jobs {
		if j.Entity == store.EntityProfile && j.Step == store.StepCreate && j.Status == store.Done && j.DstID != "" {
			out = append(out, utility.Result{Key: j.SrcID, Profile: j.DstID, Target: stampType + "=" + j.SrcID})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Key < out[b].Key })
	for i := range out {
		out[i].Line = i + 1
	}
	return out
}

// byProfile groups row indexes by cloud profile, in row order; with status set, only rows of
// that status.
func byProfile(rows []utility.Result, status string) (ids []string, groups map[string][]int) {
	groups = map[string][]int{}
	for i, r := range rows {
		if status != "" && r.Status != status {
			continue
		}
		if _, ok := groups[r.Profile]; !ok {
			ids = append(ids, r.Profile)
		}
		groups[r.Profile] = append(groups[r.Profile], i)
	}
	return ids, groups
}

func holds(ks []ohip.KeywordKey, stampType, v5 string) bool {
	for _, k := range ks {
		if k.Type == stampType && k.Keyword == v5 {
			return true
		}
	}
	return false
}

func removalBody(rows []utility.Result, idx []int, profile, stampType string) ([]byte, error) {
	var ks []transform.ProfileKeyword
	for _, i := range idx {
		ks = append(ks, transform.ProfileKeyword{Type: stampType, Value: rows[i].Key})
	}
	return json.Marshal(transform.NewRemoveKeywordsBody(profile, ks))
}

// postStamp removes the stamps of one cloud profile; rows[idx] are its Ready rows. Only store
// errors are returned: a refused call or read-back fails its rows.
func postStamp(ctx context.Context, cloud StampCloud, st *store.Store, rows []utility.Result, idx []int, profile, stampType string) error {
	jobs := make([]store.Job, len(idx))
	for n, i := range idx {
		j, err := st.Enqueue(ctx, store.EntityStampRemoval, rows[i].Key, store.StepRemove, stampFile, "")
		if err == nil && j.Status == store.Done { // removed before, stamped again since (a later post)
			j, err = st.Reopen(ctx, j, "stamp found again in OPERA Cloud")
		}
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err != nil {
			return err
		}
		jobs[n] = j
	}
	fail := func(n int, definite bool, cause string) error {
		r := &rows[idx[n]]
		r.Status, r.Severity, r.Problem = utility.Failed, "error", cause
		var err error
		if definite {
			_, err = st.Fail(ctx, jobs[n], cause)
		} else {
			_, err = st.Unknown(ctx, jobs[n], cause)
		}
		return err
	}
	body, err := removalBody(rows, idx, profile, stampType)
	if err == nil {
		err = cloud.RemoveProfileKeywords(store.WithJob(ctx, store.EntityStampRemoval, rows[idx[0]].Key, store.StepRemove), profile, body)
	}
	if err != nil {
		definite := ohip.Definite(err)
		cause := err.Error()
		if !definite {
			cause = "answer lost (" + cause + "); the next check reads OPERA Cloud first"
		}
		for n := range idx {
			if serr := fail(n, definite, cause); serr != nil {
				return serr
			}
		}
		return nil
	}
	back, err := cloud.ProfileKeywords(ctx, profile)
	for n, i := range idx {
		var serr error
		switch {
		case err != nil:
			serr = fail(n, false, fmt.Sprintf("read back failed (%v); the next check reads OPERA Cloud first", err))
		case holds(back, stampType, rows[i].Key):
			serr = fail(n, true, "read back: the stamp "+rows[i].Target+" is still on cloud profile "+profile)
		default:
			_, serr = st.Done(ctx, jobs[n], profile)
			rows[i].Status, rows[i].Problem = utility.Changed, ""
		}
		if serr != nil {
			return serr
		}
	}
	return nil
}
