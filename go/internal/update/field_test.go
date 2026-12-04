package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// noteCloud is a fake OPERA Cloud for profile notes: the notes of each cloud profile, in the
// getProfile shape. A note-add body appends its note with a new id; ignore answers 2xx and adds
// nothing.
type noteCloud struct {
	mu         sync.Mutex
	notes      map[string][]cloudNote
	puts       map[string][]string
	reads      int
	nextID     int
	refuse     error
	refuseOnce error // answered to the first call only
	ignore     bool
}

type cloudNote struct{ ID, Type, Title, Text string }

func (c *noteCloud) ProfileForUpdate(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	type note struct {
		Comment transform.ProfileNote `json:"comment"`
		ID      string                `json:"id"`
		Type    string                `json:"type"`
	}
	var ns []note
	for _, n := range c.notes[id] {
		ns = append(ns, note{Comment: transform.ProfileNote{Type: n.Type, CommentTitle: n.Title, Text: transform.CommentText{Value: n.Text}}, ID: n.ID, Type: "Comment"})
	}
	return json.Marshal(map[string]any{"comments": map[string]any{"commentInfo": ns}})
}

func (c *noteCloud) AddProfileNote(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.puts == nil {
		c.puts = map[string][]string{}
	}
	c.puts[id] = append(c.puts[id], string(body))
	if err := c.refuseOnce; err != nil {
		c.refuseOnce = nil
		return err
	}
	if c.refuse != nil {
		return c.refuse
	}
	if c.ignore {
		return nil
	}
	var b transform.NoteAddBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, i := range b.ProfileDetails.Comments.CommentInfo {
		c.nextID++
		n := i.Comment
		c.notes[id] = append(c.notes[id], cloudNote{fmt.Sprint(9000 + c.nextID), n.Type, n.CommentTitle, n.Text.Value})
	}
	return nil
}

func (c *noteCloud) putCount() int {
	n := 0
	for _, p := range c.puts {
		n += len(p)
	}
	return n
}

func csvRows(t *testing.T, in Input, text string) []csvin.Row {
	t.Helper()
	rows, err := csvin.ReadAliased(strings.NewReader(text), in.RequiredColumns(), in.Aliases)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func mappingSet(t *testing.T) *mapping.Set {
	t.Helper()
	set, err := mapping.Load("../../../mapping")
	if err != nil {
		t.Fatal(err)
	}
	return set
}

var noteAction = FieldAction{ProfileNote}

// noteFixture: 29464 and 30001 are migrated; 29464's cloud profile already holds a GEN note.
func noteFixture(t *testing.T, csv string) (Env, *noteCloud) {
	t.Helper()
	st := openStore(t)
	migrated(t, st, map[string]string{"29464": "7970519", "30001": "7970600"})
	cloud := &noteCloud{notes: map[string][]cloudNote{
		"7970519": {{"501", "GEN", "Old", "Earlier note"}},
	}}
	env := Env{
		Cloud: cloud, Store: st, Settings: config.Settings{Workers: 2}, File: "notes.csv", HotelID: "HRSSG",
		Rows:     csvRows(t, noteAction.Input(), csv),
		Resolver: transform.Resolver{Mapping: mappingSet(t)},
	}
	return env, cloud
}

func checkNotes(t *testing.T, env Env) []utility.Result {
	t.Helper()
	rows, err := noteAction.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func lineStatuses(rows []utility.Result) string {
	var s []string
	for _, r := range rows {
		s = append(s, fmt.Sprintf("%d:%s", r.Line, r.Status))
	}
	return strings.Join(s, " ")
}

// TestProfileNoteTemplate: the template lists the four columns, NAME_ID first and required,
// NOTE_TITLE optional, the note type with its mapping file.
func TestProfileNoteTemplate(t *testing.T) {
	cols := noteAction.Template()
	var names []string
	for _, c := range cols {
		names = append(names, c.Name)
	}
	if got := strings.Join(names, ","); got != "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES" {
		t.Fatalf("columns = %s", got)
	}
	if !cols[0].Required || cols[2].Required || cols[1].Mapping != "CommentTypeProfileMapping.json" || cols[0].Example == "" || cols[0].Help == "" {
		t.Errorf("template = %+v", cols)
	}
	in := noteAction.Input()
	if !in.File || strings.Join(in.RequiredColumns(), ",") != "NAME_ID,NOTE_CODE,NOTES" || noteAction.Group() != "Profile" {
		t.Errorf("input = %+v", in)
	}
}

// TestProfileNoteAliasIDColumn: a V5 report's own header (Name_ID, V5_PROFILE_ID) is read as
// NAME_ID; two headers for it are refused.
func TestProfileNoteAliasIDColumn(t *testing.T) {
	in := noteAction.Input()
	for _, h := range []string{"Name_ID", "V5_PROFILE_ID", "profile_id"} {
		rows := csvRows(t, in, h+",NOTE_CODE,NOTES\n29464,GEN,x\n")
		if rows[0].Get("NAME_ID") != "29464" {
			t.Errorf("%s: NAME_ID = %q", h, rows[0].Get("NAME_ID"))
		}
	}
	if _, err := csvin.ReadAliased(strings.NewReader("NAME_ID,V5_PROFILE_ID,NOTE_CODE,NOTES\n1,1,GEN,x\n"), in.RequiredColumns(), in.Aliases); err == nil {
		t.Error("two ID columns accepted")
	}
	if _, err := csvin.ReadAliased(strings.NewReader("NAME_ID,NOTE_CODE\n1,GEN\n"), in.RequiredColumns(), in.Aliases); err == nil || !strings.Contains(err.Error(), "NOTES") {
		t.Errorf("missing NOTES: %v", err)
	}
}

// TestProfileNoteCheck: every line's outcome, without reading OPERA Cloud (phase 55). Unmapped
// code = Error (never sent as ""), not in the job store = Waiting, a repeated line = Ignore, the
// rest Ready, the note already in OPERA Cloud too (profile notes are sent with PUT: never read).
func TestProfileNoteCheck(t *testing.T) {
	env, cloud := noteFixture(t, "Name_ID,NOTE_CODE,NOTE_TITLE,NOTES\n"+
		"29464,CCOMMENT,Allergy,Feathers\n"+ // 2: CCOMMENT maps to GEN: new
		"29464,XYZ,,Some text\n"+ // 3: unmapped
		"55555,GEN,,Some text\n"+ // 4: not migrated
		"29464,GEN,old,  earlier   NOTE\n"+ // 5: the cloud's note
		"29464,CCOMMENT,Allergy,Feathers\n"+ // 6: repeats 2
		"30001,GEN,Old,Another text\n"+ // 7: new
		"29464,GEN,Old,Changed text\n"+ // 8: same type and title, other text: added
		",GEN,,x\n"+ // 9: no ID
		"30001,GEN,,\n") // 10: no text
	rows := checkNotes(t, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Error 4:Waiting 5:Ready 6:Ignore 7:Ready 8:Ready 9:Error 10:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[1].Code != "XYZ" || !strings.Contains(rows[1].Problem, "NOTE_CODE") {
		t.Errorf("unmapped = %+v", rows[1])
	}
	if rows[2].Severity != transform.SeverityPending {
		t.Errorf("waiting = %+v", rows[2])
	}
	if rows[0].Profile != "7970519" || rows[0].Target != "GEN / Allergy" || rows[4].Target != "GEN / Allergy" {
		t.Errorf("ready = %+v / %+v", rows[0], rows[4])
	}
	if cloud.reads != 0 || cloud.putCount() != 0 {
		t.Errorf("reads %d, puts %d", cloud.reads, cloud.putCount())
	}
}

// TestProfileNoteDryRunSendsNothing: one request per Ready line, the collection's body, and
// nothing sent.
func TestProfileNoteDryRunSendsNothing(t *testing.T) {
	env, cloud := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n29464,CCOMMENT,Allergy,Feathers\n30001,GEN,,No title\n")
	rows := checkNotes(t, env)
	reqs, err := noteAction.Plan(env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 || reqs[0].Name != "7970519-line2" || reqs[0].Method != "PUT" || reqs[0].Operation != "putProfile" || reqs[0].Path != "/crm/v1/profiles/7970519" {
		t.Fatalf("requests = %+v", reqs)
	}
	want := `{"profileDetails":{"comments":{"commentInfo":[{"comment":{"commentTitle":"Allergy","confidential":false,"hotelId":"HRSSG","internal":true,"overrideInternal":false,"text":{"language":"en","value":"Feathers"},"type":"GEN"}}]}}}`
	if string(reqs[0].Body) != want {
		t.Errorf("body\n got %s\nwant %s", reqs[0].Body, want)
	}
	if strings.Contains(string(reqs[1].Body), "commentTitle") {
		t.Errorf("empty title sent: %s", reqs[1].Body)
	}
	if cloud.putCount() != 0 {
		t.Error("a dry run sent a request")
	}
	if s := utility.PlanSummary(rows); s.Changed != 2 {
		t.Errorf("plan summary = %+v", s)
	}
}

// TestProfileNotePostAndReRun: the post adds each note with one call and no read, and records
// the job; a re-run finds every line Done in the job store and sends nothing.
func TestProfileNotePostAndReRun(t *testing.T) {
	csv := "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n29464,CCOMMENT,Allergy,Feathers\n29464,GEN,,Second\n30001,GEN,,Third\n55555,GEN,,Waits\n"
	env, cloud := noteFixture(t, csv)
	rows := checkNotes(t, env)
	sum, err := noteAction.Post(context.Background(), env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Changed 3:Changed 4:Changed 5:Waiting" {
		t.Fatalf("statuses = %s", got)
	}
	if sum.Changed != 3 || sum.Waiting != 1 || sum.Failed != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if n := len(cloud.notes["7970519"]); n != 3 || cloud.notes["7970519"][0].ID != "501" {
		t.Errorf("cloud notes = %+v", cloud.notes["7970519"])
	}
	if cloud.reads != 0 || cloud.putCount() != 3 {
		t.Errorf("reads %d, puts %d: want 0 and one per line", cloud.reads, cloud.putCount())
	}
	jobs, _ := env.Store.Jobs(context.Background(), time.Time{}, time.Time{})
	done := 0
	for _, j := range jobs {
		if j.Entity == store.EntityMissingData {
			if j.Step != "profile-note" || j.Status != store.Done || !(strings.HasPrefix(j.SrcID, "29464|") || strings.HasPrefix(j.SrcID, "30001|")) || j.File != "notes.csv" {
				t.Errorf("job = %+v", j)
			}
			done++
		}
	}
	if done != 3 {
		t.Errorf("%d missingData jobs done", done)
	}
	puts := cloud.putCount()
	rows = checkNotes(t, env)
	if got := lineStatuses(rows); got != "2:Done 3:Done 4:Done 5:Waiting" || rows[0].Problem != "sent by an earlier run" {
		t.Errorf("re-run statuses = %s %+v", got, rows[0])
	}
	if _, err := noteAction.Post(context.Background(), env, rows); err != nil || cloud.putCount() != puts {
		t.Errorf("re-run sent %d request(s), err %v", cloud.putCount()-puts, err)
	}
}

// TestProfileNoteFailedLineDoesNotStop: a refused line is Failed with OHIP's answer and the next
// line is still sent (phase 55); nothing is read, before or after.
func TestProfileNoteFailedLineDoesNotStop(t *testing.T) {
	env, cloud := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n29464,GEN,,First\n29464,GEN,,Second\n30001,GEN,,Third\n")
	env.Settings.Workers = 1
	cloud.refuseOnce = &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "bad note"}
	rows := checkNotes(t, env)
	sum, err := noteAction.Post(context.Background(), env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Failed 3:Changed 4:Changed" {
		t.Fatalf("statuses = %s", got)
	}
	if !strings.Contains(rows[0].Problem, "bad note") || sum.Failed != 1 || sum.Changed != 2 {
		t.Errorf("problem %q, summary %+v", rows[0].Problem, sum)
	}
	if cloud.reads != 0 || cloud.putCount() != 3 {
		t.Errorf("reads %d, puts %d", cloud.reads, cloud.putCount())
	}
	j, _, _ := env.Store.Get(context.Background(), store.EntityMissingData, jobKey("29464", Item{Key: transform.NoteKey("GEN", "", "First")}), "profile-note")
	if j.Status != store.Failed {
		t.Errorf("job = %+v", j)
	}
	// The failed line is sent again by the next post.
	rows = checkNotes(t, env)
	if got := lineStatuses(rows); got != "2:Ready 3:Done 4:Done" {
		t.Errorf("re-run statuses = %s", got)
	}
}

// TestProfileNoteAnswerIsResult: a 2xx is Changed without a read-back (the answer decides);
// a lost answer on a list item (a note) is not sent again: the next check reports it.
func TestProfileNoteAnswerIsResult(t *testing.T) {
	env, cloud := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n30001,GEN,,First\n")
	cloud.ignore = true
	rows := checkNotes(t, env)
	noteAction.Post(context.Background(), env, rows)
	if rows[0].Status != utility.Changed || cloud.reads != 0 {
		t.Errorf("row = %+v, reads %d", rows[0], cloud.reads)
	}
	env, cloud = noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n30001,GEN,,First\n")
	cloud.refuse = errors.New("connection reset")
	rows = checkNotes(t, env)
	noteAction.Post(context.Background(), env, rows)
	if rows[0].Status != utility.Failed || !strings.Contains(rows[0].Problem, "answer lost") || !strings.Contains(rows[0].Problem, "not sent again") {
		t.Errorf("lost = %+v", rows[0])
	}
	cloud.refuse = nil
	rows = checkNotes(t, env)
	if rows[0].Status != utility.Error || !strings.Contains(rows[0].Problem, "check it there") {
		t.Errorf("re-check = %+v", rows[0])
	}
	if _, err := noteAction.Post(context.Background(), env, rows); err != nil || cloud.putCount() != 1 {
		t.Errorf("resent: puts %d, err %v", cloud.putCount(), err)
	}
}

// TestFieldLockedRetried: OPERA's "being changed by user" (GEN01292) is tried again after the
// pause and the line goes through; locked every time = Failed, and the next line still goes.
func TestFieldLockedRetried(t *testing.T) {
	defer func(d []time.Duration) { lockDelays = d }(lockDelays)
	lockDelays = []time.Duration{0, 0}
	locked := &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "This reservation is being changed by user PDXSIN.; OPERAWS-GEN01292"}
	env, cloud := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n30001,GEN,,First\n")
	cloud.refuseOnce = locked
	rows := checkNotes(t, env)
	noteAction.Post(context.Background(), env, rows)
	if rows[0].Status != utility.Changed || cloud.putCount() != 2 {
		t.Errorf("row = %+v, puts %d", rows[0], cloud.putCount())
	}
	env, cloud = noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n30001,GEN,,First\n29464,GEN,,Second\n")
	env.Settings.Workers = 1
	cloud.refuse = locked
	rows = checkNotes(t, env)
	noteAction.Post(context.Background(), env, rows)
	if got := lineStatuses(rows); got != "2:Failed 3:Failed" || cloud.putCount() != 6 || !strings.Contains(rows[0].Problem, "GEN01292") {
		t.Errorf("statuses %s, puts %d, %q", got, cloud.putCount(), rows[0].Problem)
	}
}

// TestFieldLimit: --limit keeps n Ready lines; the others are Ignore and not sent.
func TestFieldLimit(t *testing.T) {
	env, cloud := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n29464,GEN,,First\n30001,GEN,,Second\n55555,GEN,,Waits\n")
	rows := checkNotes(t, env)
	Limit(rows, 1)
	if got := lineStatuses(rows); got != "2:Ready 3:Ignore 4:Waiting" || !strings.Contains(rows[1].Problem, "--limit 1") {
		t.Fatalf("statuses = %s %+v", got, rows[1])
	}
	noteAction.Post(context.Background(), env, rows)
	if cloud.putCount() != 1 || rows[0].Status != utility.Changed {
		t.Errorf("puts %d, rows %s", cloud.putCount(), lineStatuses(rows))
	}
}

// TestFieldNeedsMappingAndHotel: no mapping or hotel stops before any call.
func TestFieldNeedsMappingAndHotel(t *testing.T) {
	env, _ := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n29464,GEN,,x\n")
	e := env
	e.HotelID = ""
	if err := noteAction.Validate(e); err == nil {
		t.Error("no hotel accepted")
	}
	e = env
	e.Resolver.Mapping = nil
	if _, err := noteAction.Check(context.Background(), e); err == nil {
		t.Error("no mapping accepted")
	}
}

// slotCloud is a fake single-value field: one value per profile.
type slotCloud struct{ value map[string]string }

// slotField is a single-value field; guard makes it a POST field.
func slotField(guard bool, sent, reads *int) FieldAction {
	return FieldAction{Field{
		Name: "test-slot", Entity: store.EntityProfile, Guard: guard,
		Columns: []Column{{Name: "NAME_ID", Required: true}, {Name: "VALUE", Required: true}},
		Parse: func(_ Env, row csvin.Row) (Item, string, error) {
			v := row.Get("VALUE")
			return Item{Key: "v|" + v, Slot: "v", Value: v, Label: "value"}, "", nil
		},
		Read: func(_ context.Context, cloud any, id string) ([]CloudItem, error) {
			*reads++
			if v := cloud.(*slotCloud).value[id]; v != "" {
				return []CloudItem{{Key: "v|" + v, Slot: "v", Value: v}}, nil
			}
			return nil, nil
		},
		Body: func(Env, string, Item) (Request, error) { return Request{Body: []byte("{}")}, nil },
		Send: func(context.Context, any, string, []byte) error { *sent++; return nil },
	}}
}

func slotEnv(t *testing.T, a FieldAction) Env {
	st := openStore(t)
	migrated(t, st, map[string]string{"1": "C1", "2": "C2", "3": "C3"})
	return Env{
		Cloud: &slotCloud{value: map[string]string{"C1": "OLD", "C2": "NEW"}}, Store: st, HotelID: "H",
		Rows:     csvRows(t, a.Input(), "NAME_ID,VALUE\n1,NEW\n2,NEW\n3,NEW\n"),
		Resolver: transform.Resolver{Mapping: &mapping.Set{}},
	}
}

// TestFieldGuard: a POST field's check reads nothing; its post reads each record once, before
// sending: another value there = Differs (the cloud's value beside the CSV's), the same = Done,
// neither sent; empty = sent.
func TestFieldGuard(t *testing.T) {
	sent, reads := 0, 0
	a := slotField(true, &sent, &reads)
	env := slotEnv(t, a)
	rows, err := a.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Ready 3:Ready 4:Ready" || reads != 0 {
		t.Fatalf("check: %s, reads %d", got, reads)
	}
	s, err := a.Post(context.Background(), env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Differs 3:Done 4:Changed" {
		t.Fatalf("post: %s", got)
	}
	if rows[0].Cloud != "OLD" || rows[0].Code != "NEW" || rows[1].Problem != "already in OPERA Cloud" {
		t.Errorf("differs %+v, done %+v", rows[0], rows[1])
	}
	if sent != 1 || reads != 3 || s.Differs != 1 || s.Changed != 1 {
		t.Errorf("sent %d, reads %d, summary %+v", sent, reads, s)
	}
}

// TestFieldPUTNeverReads: a PUT field is never read: every line is sent, a value in OPERA Cloud
// replaced (phase 55, user 2026-12-01).
func TestFieldPUTNeverReads(t *testing.T) {
	sent, reads := 0, 0
	a := slotField(false, &sent, &reads)
	env := slotEnv(t, a)
	rows, _ := a.Check(context.Background(), env)
	if _, err := a.Post(context.Background(), env, rows); err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Changed 3:Changed 4:Changed" || sent != 3 || reads != 0 {
		t.Errorf("%s, sent %d, reads %d", got, sent, reads)
	}
}

// putGuards are the PUT fields that read before sending: a cloud value never overwritten.
var putGuards = map[string]bool{"reservation-ta-record-locator": true}

// TestGuardIsPOST: the fields sent with POST read for duplicates, and of the PUT fields only
// those in putGuards.
func TestGuardIsPOST(t *testing.T) {
	for _, act := range List() {
		f, ok := act.(FieldAction)
		if !ok {
			continue
		}
		post := strings.HasPrefix(f.F.Operation, "post")
		if !post && !strings.HasPrefix(f.F.Operation, "put") {
			t.Errorf("%s: operation %q is neither post nor put", f.F.Name, f.F.Operation)
		}
		if f.F.Guard != (post || putGuards[f.F.Name]) || (f.F.Guard && f.F.Read == nil) {
			t.Errorf("%s (%s): Guard %v, Read set %v", f.F.Name, f.F.Operation, f.F.Guard, f.F.Read != nil)
		}
	}
}
