package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// subLists are the sub-record lists of a stored profile: path to the list, and the field that
// holds the content of one entry ("" = the entry is the record itself, as for memberships).
var subLists = []struct {
	path    []string
	content string
	prefix  string
}{
	{[]string{"addresses", "addressInfo"}, "address", "ADDR"},
	{[]string{"telephones", "telephoneInfo"}, "telephone", "PH"},
	{[]string{"emails", "emailInfo"}, "email", "EM"},
	{[]string{"uRLs", "uRLInfo"}, "url", "URL"},
	{[]string{"comments", "commentInfo"}, "comment", "NT"},
	{[]string{"customer", "identifications", "identificationInfo"}, "identification", "ID"},
}

// subList returns the list at path in m, creating the parents when create is set.
func subList(m map[string]any, path []string, create bool) ([]any, func([]any)) {
	cur := m
	for _, k := range path[:len(path)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			if !create {
				return nil, func([]any) {}
			}
			next = map[string]any{}
			cur[k] = next
		}
		cur = next
	}
	last := path[len(path)-1]
	l, _ := cur[last].([]any)
	return l, func(v []any) { cur[last] = v }
}

// assignSubRecordIDs gives every stored sub-record an id, as OPERA does. Addresses keep the
// ADDR<n> ids the AR account tests expect.
func assignSubRecordIDs(m map[string]any) {
	for _, s := range subLists {
		l, _ := subList(m, s.path, false)
		for i, e := range l {
			e := e.(map[string]any)
			if _, ok := e["id"]; ok {
				continue
			}
			e["id"] = fmt.Sprint(s.prefix, i+1)
			if s.prefix != "ADDR" {
				e["type"] = s.content
			}
		}
	}
}

func (f *fakeCloud) ProfileForUpdate(_ context.Context, id string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.profileReads++
	d, ok := f.profiles[id]
	if !ok {
		return nil, &ohip.HTTPError{Op: "getProfile", Status: 404, Detail: "profile not found"}
	}
	return d, nil
}

// UpdateProfile applies a putProfile the way OPERA does: content + id updates that record,
// content without id adds one, id only removes it; a membership already there is refused
// (known bug 4); other sections replace what is stored.
func (f *fakeCloud) UpdateProfile(ctx context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.profilePuts++
	f.profilePutBodies = append(f.profilePutBodies, string(body))
	f.profilePutOnce = append(f.profilePutOnce, ohip.IsNoRepeat(ctx))
	var err error
	lost := false
	if f.profilePutErr != nil {
		err, lost = f.profilePutErr(f.profilePuts)
	}
	if err != nil && !lost {
		return err
	}
	if f.profilePutDrop {
		return nil
	}
	var b struct {
		ProfileDetails map[string]any `json:"profileDetails"`
	}
	if e := json.Unmarshal(body, &b); e != nil {
		return &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: e.Error()}
	}
	var m map[string]any
	json.Unmarshal(f.profiles[id], &m)
	in := b.ProfileDetails

	for _, s := range subLists {
		sent, _ := subList(in, s.path, false)
		if len(sent) == 0 {
			continue
		}
		have, set := subList(m, s.path, true)
		for _, e := range sent {
			e := e.(map[string]any)
			eid, _ := e["id"].(string)
			content, hasContent := e[s.content]
			switch {
			case eid == "":
				f.next++
				have = append(have, map[string]any{s.content: content, "id": fmt.Sprint(s.prefix, "N", f.next), "type": s.content})
			case !hasContent:
				var kept []any
				for _, h := range have {
					if h.(map[string]any)["id"] != eid {
						kept = append(kept, h)
					}
				}
				have = kept
			default:
				found := false
				for _, h := range have {
					if h.(map[string]any)["id"] == eid {
						h.(map[string]any)[s.content], found = content, true
					}
				}
				if !found {
					return &ohip.HTTPError{Op: "putProfile", Status: 404, Detail: s.content + " " + eid + " not found"}
				}
			}
		}
		set(have)
	}
	if pm, ok := in["profileMemberships"].(map[string]any); ok {
		have, set := subList(m, []string{"profileMemberships", "profileMembership"}, true)
		for _, e := range pm["profileMembership"].([]any) {
			e := e.(map[string]any)
			for _, h := range have {
				if h.(map[string]any)["membershipType"] == e["membershipType"] {
					return &ohip.HTTPError{Op: "putProfile", Status: 409, Detail: "active membership exists"}
				}
			}
			have = append(have, e)
		}
		set(have)
	}
	for k, v := range in {
		switch k {
		case "addresses", "telephones", "emails", "uRLs", "comments", "profileMemberships":
		case "customer":
			c, _ := m["customer"].(map[string]any)
			if c == nil {
				c = map[string]any{}
				m["customer"] = c
			}
			for ck, cv := range v.(map[string]any) {
				if ck != "identifications" {
					c[ck] = cv
				}
			}
		default:
			m[k] = v
		}
	}
	f.profiles[id], _ = json.Marshal(m)
	return err
}

// stored decodes a fake cloud profile for the checks.
func (f *fakeCloud) stored(t *testing.T, id string) transform.CloudProfile {
	t.Helper()
	f.mu.Lock()
	raw := f.profiles[id]
	f.mu.Unlock()
	c, err := transform.ParseCloudProfile(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// changeFile rewrites one profile sample in place.
func changeFile(t *testing.T, path, old, new string) {
	t.Helper()
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s holds no %q", path, old)
	}
	os.WriteFile(path, []byte(strings.Replace(string(b), old, new, 1)), 0o644)
}

// TestPostProfileUpdated: phase 19b acceptance offline. A changed export updates the cloud
// profile in place: the changed phone gets the new number under its cloud id, no sub-record is
// added twice, the version is stored, and a re-run sends nothing.
func TestPostProfileUpdated(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	if res, _ := Post(ctx, files, opt); res.Profiles.Created != 1 {
		t.Fatalf("create: %+v", res.Profiles)
	}
	j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepCreate)
	before := cloud.stored(t, j.DstID)
	if n := len(before.Records[transform.KindTelephone]); n != 3 {
		t.Fatalf("%d phones after the create", n)
	}

	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")
	res, _ := Post(ctx, files, opt)
	if res.Profiles.Updated != 1 || cloud.profilePuts != 1 {
		t.Fatalf("update: %+v, %d PUTs %v", res.Profiles, cloud.profilePuts, res.Problems)
	}
	after := cloud.stored(t, j.DstID)
	for _, k := range []string{transform.KindAddress, transform.KindTelephone, transform.KindEmail} {
		if len(after.Records[k]) != len(before.Records[k]) {
			t.Errorf("%s: %d records before, %d after", k, len(before.Records[k]), len(after.Records[k]))
		}
	}
	var numbers []string
	for _, r := range after.Records[transform.KindTelephone] {
		numbers = append(numbers, r.ID+"="+r.Content)
	}
	if got := strings.Join(numbers, " "); !strings.Contains(got, "PH3=662552999") || strings.Contains(got, "=662552940") {
		t.Errorf("phones %s", got)
	}
	body := cloud.profilePutBodies[0]
	for _, want := range []string{`"profileIdList":[{"id":"` + j.DstID + `","type":"Profile"}]`, `"id":"PH3"`} {
		if !strings.Contains(body, want) {
			t.Errorf("update body lacks %s:\n%s", want, body)
		}
	}
	for _, never := range []string{"commissionInfoList", "companyDetails", "keywords", "preferenceCollection"} {
		if strings.Contains(body, never) {
			t.Errorf("update body holds %s", never)
		}
	}

	res, _ = Post(ctx, files, opt)
	if cloud.profilePuts != 1 || res.Profiles.Skipped != 1 {
		t.Errorf("re-run: %d PUTs, %+v", cloud.profilePuts, res.Profiles)
	}
}

// TestPostProfileUpdateReadBackFails: OPERA answers 200 but stores nothing; the update fails,
// and the next post reads the cloud again and updates without a duplicate.
func TestPostProfileUpdateReadBackFails(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	Post(ctx, files, opt)
	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")

	cloud.profilePutDrop = true
	res, _ := Post(ctx, files, opt)
	if res.Profiles.Failed != 1 || !hasProblem(res.Problems, "read-back differs") || res.Files[files[0]] != FilePending {
		t.Fatalf("dropped update: %+v %v file %s", res.Profiles, res.Problems, res.Files[files[0]])
	}
	cloud.profilePutDrop = false
	if res, _ = Post(ctx, files, opt); res.Profiles.Updated != 1 {
		t.Fatalf("retry: %+v %v", res.Profiles, res.Problems)
	}
	j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepCreate)
	if n := len(cloud.stored(t, j.DstID).Records[transform.KindTelephone]); n != 3 {
		t.Errorf("%d phones after the retry", n)
	}
}

// TestPostProfileUpdateRefused (phase 37c): OPERA refuses the update of a profile it holds; the
// profile counts as failed and its file goes to Failed_update, not Failed.
func TestPostProfileUpdateRefused(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	Post(ctx, files, opt)
	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")

	cloud.profilePutErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "invalid phone"}, false
	}
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepUpdate)
	if res.Profiles.Failed != 1 || j.Status != store.Failed || res.Files[files[0]] != FilePending { // phase 39b
		t.Errorf("counts %+v job %+v file %s", res.Profiles, j, res.Files[files[0]])
	}
}

// TestPostProfileUpdateLostAnswer: the answer of the PUT is lost although OPERA stored it; the
// next post sends it again with the ids it reads, so nothing is added twice.
func TestPostProfileUpdateLostAnswer(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	Post(ctx, files, opt)
	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")

	cloud.profilePutErr = func(n int) (error, bool) {
		if n == 1 {
			return errors.New("context deadline exceeded"), true
		}
		return nil, false
	}
	if res, _ := Post(ctx, files, opt); res.Profiles.Unfinished != 1 {
		t.Fatalf("lost answer: %+v %v", res.Profiles, res.Problems)
	}
	if res, _ := Post(ctx, files, opt); res.Profiles.Updated != 1 || cloud.profilePuts != 2 {
		t.Fatalf("resend: %+v, %d PUTs", res.Profiles, cloud.profilePuts)
	}
	j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepCreate)
	if n := len(cloud.stored(t, j.DstID).Records[transform.KindTelephone]); n != 3 {
		t.Errorf("%d phones after the resend", n)
	}
}

// updateNotes runs profileUpdater on a stored profile with one note, the V5 version with new text.
func updateNotes(t *testing.T, cloud *fakeCloud) (string, error) {
	t.Helper()
	ctx := context.Background()
	note := func(text string) *transform.ProfileComments {
		return &transform.ProfileComments{CommentInfo: []transform.ProfileCommentInfo{{Comment: transform.ProfileNote{CommentTitle: "Pillow", Text: transform.CommentText{Value: text}, Type: "GEN"}}}}
	}
	d := func(text string) *transform.ProfileDetails {
		return &transform.ProfileDetails{Comments: note(text), ProfileType: "Guest", StatusCode: "Active",
			Customer: &transform.Customer{PersonName: []transform.PersonName{{NameType: "Primary", Surname: "Lee"}}}}
	}
	old, _ := json.Marshal(transform.ProfileBody{ProfileDetails: d("soft")})
	id, err := cloud.CreateProfile(ctx, "postProfile", old)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(transform.ProfileBody{ProfileDetails: d("hard")})
	opt := PostOptions{Cloud: cloud}
	return id, profileUpdater(opt, func(_, _, _, p string) { t.Log(p) }, false)(ctx, id, raw)
}

// TestPostProfileUpdateNotes: a note with the same type and title and new text is removed with
// its own id-only PUT first, read back, then added again by the update.
func TestPostProfileUpdateNotes(t *testing.T) {
	cloud := newFakeCloud()
	id, err := updateNotes(t, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if cloud.profilePuts != 2 || cloud.profilePutBodies[0] != `{"profileDetails":{"comments":{"commentInfo":[{"id":"NT1","type":"comment"}]}},"profileIdList":[{"id":"`+id+`","type":"Profile"}]}` {
		t.Fatalf("%d PUTs, first %s", cloud.profilePuts, cloud.profilePutBodies[0])
	}
	notes := cloud.stored(t, id).Records[transform.KindComment]
	if len(notes) != 1 || notes[0].Content != "hard" || notes[0].ID == "NT1" {
		t.Errorf("notes after the update %+v", notes)
	}
}

// TestPostProfileUpdateNoteRemoveFails: when the removal is refused, the update is not sent;
// the next attempt finds the old note and removes it first again.
func TestPostProfileUpdateNoteRemoveFails(t *testing.T) {
	cloud := newFakeCloud()
	cloud.profilePutErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "refused"}, false
		}
		return nil, false
	}
	if _, err := updateNotes(t, cloud); err == nil || !ohip.Definite(err) || cloud.profilePuts != 1 {
		t.Fatalf("refused removal: %v, %d PUTs", err, cloud.profilePuts)
	}
	cloud.profilePutDrop = true // a removal answered 200 that removed nothing
	cloud.profilePutErr = nil
	cloud.profilePuts = 0
	_, err := updateNotes(t, cloud)
	var rb readBackErr
	if !errors.As(err, &rb) || cloud.profilePuts != 1 {
		t.Errorf("removal not stored: %v, %d PUTs", err, cloud.profilePuts)
	}
}

// TestPlanProfileUpdate: the dry run plans one putProfile for a profile in the cloud whose
// export changed (updateChangedRecords on), none when unchanged or when the setting is off.
func TestPlanProfileUpdate(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepCreate)

	opt := options(t, 2, st)
	opt.UpdateChanged = true
	puts := func() (n int, p *Plan) {
		p, err := BuildPlan(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Requests {
			if r.Operation == "putProfile" && r.Path == "/crm/v1/profiles/"+j.DstID {
				n++
			}
		}
		return n, p
	}
	if n, _ := puts(); n != 0 {
		t.Errorf("unchanged export: %d putProfile planned", n)
	}
	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")
	n, p := puts()
	if n != 1 || p.Profiles.Updates != 1 || p.Profiles.Skipped != 1 {
		t.Errorf("changed export: %d putProfile, %+v", n, p.Profiles)
	}
	opt.UpdateChanged = false
	if n, p := puts(); n != 0 || p.Changed != 1 {
		t.Errorf("setting off: %d putProfile, %d changed", n, p.Changed)
	}
}
