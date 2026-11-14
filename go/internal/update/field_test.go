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
// getProfile shape. A note-add body appends its note with a new id; dropOthers makes the PUT
// replace every note (an earlier note lost), ignore answers 2xx and adds nothing.
type noteCloud struct {
	mu         sync.Mutex
	notes      map[string][]cloudNote
	puts       map[string][]string
	reads      int
	nextID     int
	refuse     error
	dropOthers bool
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
	if c.dropOthers {
		c.notes[id] = nil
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

// TestProfileNoteCheck: every line's outcome. Unmapped code = Error (never sent as ""), not in
// the job store = Waiting, the same note in OPERA Cloud (case and spaces aside) = Done, a
// repeated line = Ignore, a new note = Ready; a note of the same type and title with another
// text is added too (notes are a list), never Differs. One read per cloud profile.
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
	if got, want := lineStatuses(rows), "2:Ready 3:Error 4:Waiting 5:Done 6:Ignore 7:Ready 8:Ready 9:Error 10:Error"; got != want {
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
	if cloud.reads != 2 || cloud.putCount() != 0 {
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

// TestProfileNotePostAndReRun: the post adds each note, reads it back with the earlier note
// still there and records the job; a re-run finds every line Done and sends nothing.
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
	if got := lineStatuses(rows); got != "2:Done 3:Done 4:Done 5:Waiting" {
		t.Errorf("re-run statuses = %s", got)
	}
	if _, err := noteAction.Post(context.Background(), env, rows); err != nil || cloud.putCount() != puts {
		t.Errorf("re-run sent %d request(s), err %v", cloud.putCount()-puts, err)
	}
}

// TestProfileNoteEarlierNoteLostStops: a read-back without a note read before fails the line
// and the run stops: the next line is not sent.
func TestProfileNoteEarlierNoteLostStops(t *testing.T) {
	env, cloud := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n29464,GEN,,First\n29464,GEN,,Second\n")
	env.Settings.Workers = 1
	cloud.dropOthers = true
	rows := checkNotes(t, env)
	sum, err := noteAction.Post(context.Background(), env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Failed 3:Ready" {
		t.Fatalf("statuses = %s", got)
	}
	if !strings.Contains(rows[0].Problem, "id 501") || !strings.Contains(rows[1].Problem, "stopped") {
		t.Errorf("problems = %q / %q", rows[0].Problem, rows[1].Problem)
	}
	if cloud.putCount() != 1 || sum.Failed != 1 || sum.Waiting != 1 {
		t.Errorf("puts %d, summary %+v", cloud.putCount(), sum)
	}
	j, _, _ := env.Store.Get(context.Background(), store.EntityMissingData, jobKey("29464", Item{Key: transform.NoteKey("GEN", "", "First")}), "profile-note")
	if j.Status != store.Failed {
		t.Errorf("job = %+v", j)
	}
}

// TestProfileNoteNotStoredFails: a 2xx that stores nothing is Failed (the read-back decides),
// and a refused call fails the line with nothing else sent.
func TestProfileNoteNotStoredFails(t *testing.T) {
	env, cloud := noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n30001,GEN,,First\n")
	cloud.ignore = true
	rows := checkNotes(t, env)
	noteAction.Post(context.Background(), env, rows)
	if rows[0].Status != utility.Failed || !strings.Contains(rows[0].Problem, "not in OPERA Cloud") {
		t.Errorf("row = %+v", rows[0])
	}
	env, cloud = noteFixture(t, "NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n30001,GEN,,First\n")
	cloud.refuse = &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "bad"}
	rows = checkNotes(t, env)
	noteAction.Post(context.Background(), env, rows)
	if rows[0].Status != utility.Failed {
		t.Errorf("row = %+v", rows[0])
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

// TestFieldDiffers: a single-value field holding another value in OPERA Cloud is Differs, with
// the cloud's value beside the CSV's, and never sent; the same value is Done; empty = Ready.
func TestFieldDiffers(t *testing.T) {
	sent := 0
	f := Field{
		Name: "test-slot", Entity: store.EntityProfile,
		Columns: []Column{{Name: "NAME_ID", Required: true}, {Name: "VALUE", Required: true}},
		Parse: func(_ Env, row csvin.Row) (Item, string, error) {
			v := row.Get("VALUE")
			return Item{Key: "v|" + v, Slot: "v", Value: v, Label: "value"}, "", nil
		},
		Read: func(_ context.Context, cloud any, id string) ([]CloudItem, error) {
			if v := cloud.(*slotCloud).value[id]; v != "" {
				return []CloudItem{{Key: "v|" + v, Slot: "v", Value: v}}, nil
			}
			return nil, nil
		},
		Body: func(Env, string, Item) (Request, error) { return Request{Body: []byte("{}")}, nil },
		Send: func(context.Context, any, string, []byte) error { sent++; return errors.New("never") },
	}
	a := FieldAction{f}
	st := openStore(t)
	migrated(t, st, map[string]string{"1": "C1", "2": "C2", "3": "C3"})
	env := Env{
		Cloud: &slotCloud{value: map[string]string{"C1": "OLD", "C2": "NEW"}}, Store: st, HotelID: "H",
		Rows:     csvRows(t, a.Input(), "NAME_ID,VALUE\n1,NEW\n2,NEW\n3,NEW\n"),
		Resolver: transform.Resolver{Mapping: &mapping.Set{}},
	}
	rows, err := a.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Differs 3:Done 4:Ready" {
		t.Fatalf("statuses = %s", got)
	}
	if rows[0].Cloud != "OLD" || rows[0].Code != "NEW" {
		t.Errorf("differs = %+v", rows[0])
	}
	rows[2].Status = utility.Done // keep the post to the Differs line
	if s, _ := a.Post(context.Background(), env, rows); sent != 0 || s.Differs != 1 {
		t.Errorf("sent %d, summary %+v", sent, s)
	}
}
