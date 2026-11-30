package update

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// commentCloud is a fake OPERA Cloud for reservation comments and block notes: the comments of
// each cloud record, in the getReservation / getBlock shapes. A comment-add body appends its
// comment with a new id; dropOthers makes the PUT replace every comment.
type commentCloud struct {
	mu         sync.Mutex
	items      map[string][]cloudComment
	puts       []string
	nextID     int
	dropOthers bool
}

type cloudComment struct{ ID, Type, Location, Title, Text string }

func (c *commentCloud) list(id string) []map[string]any {
	var out []map[string]any
	for _, n := range c.items[id] {
		out = append(out, map[string]any{"id": n.ID, "type": "Comment", "comment": map[string]any{
			"type": n.Type, "notificationLocation": n.Location, "commentTitle": n.Title, "text": map[string]any{"value": n.Text},
		}})
	}
	return out
}

func (c *commentCloud) ReservationForUpdate(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.Marshal(map[string]any{"comments": c.list(id)})
}

func (c *commentCloud) BlockComments(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.Marshal(map[string]any{"blocks": map[string]any{"blockInfo": []any{map[string]any{"block": map[string]any{"comments": map[string]any{"commentInfo": c.list(id)}}}}}})
}

func (c *commentCloud) add(id string, n cloudComment, body []byte) {
	c.puts = append(c.puts, string(body))
	if c.dropOthers {
		c.items[id] = nil
	}
	c.nextID++
	n.ID = fmt.Sprint(800 + c.nextID)
	c.items[id] = append(c.items[id], n)
}

func (c *commentCloud) AddReservationComment(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b transform.ResCommentAddBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	x := b.Reservations[0].Comments[0].Comment
	c.add(id, cloudComment{Type: x.Type, Location: x.NotificationLocation, Text: x.Text.Value}, body)
	return nil
}

func (c *commentCloud) AddBlockNote(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b transform.BlockNoteAddBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	x := b.Blocks[0].Comments.CommentInfo[0].Comment
	c.add(id, cloudComment{Type: x.Type, Title: x.CommentTitle, Text: x.Text.Value}, body)
	return nil
}

// migratedAs seeds done create jobs of an entity: V5 ID -> cloud ID.
func migratedAs(t *testing.T, st *store.Store, entity string, pairs map[string]string) {
	t.Helper()
	ctx := context.Background()
	for v5, cloud := range pairs {
		j, err := st.Enqueue(ctx, entity, v5, store.StepCreate, "x.xml", "h")
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err == nil {
			_, err = st.Done(ctx, j, cloud)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// blockCatalogue is the testdata snapshot plus the block note types (GEN, RES) and the
// reservation comment locations (getListOfValues ReservationNoteTypes).
func blockCatalogue(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	src, dir := "../../../testdata/catalogue", t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(src, e.Name()))
		os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "noteTypesBlock.json"), []byte(`{"items":[{"code":"GEN","description":""},{"code":"RES","description":""}],"list":"noteTypesBlock","source":"cloud"}`), 0o644)
	os.WriteFile(filepath.Join(dir, "noteLocationsReservation.json"), []byte(`{"items":[{"code":"CASHIER","description":""},{"code":"GENERAL","description":""},{"code":"IN HOUSE","description":""},{"code":"RESERVATION","description":""}],"list":"noteLocationsReservation","source":"cloud"}`), 0o644)
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func commentEnv(t *testing.T, a FieldAction, entity string, csv string, cloud any) Env {
	t.Helper()
	st := openStore(t)
	migratedAs(t, st, entity, map[string]string{"V1": "C1", "V2": "C2"})
	return Env{
		Cloud: cloud, Store: st, Settings: config.Settings{Workers: 2}, File: "c.csv", HotelID: "HRSSG",
		Rows:     csvRows(t, a.Input(), csv),
		Resolver: transform.Resolver{Mapping: mappingSet(t), Catalogue: blockCatalogue(t)},
	}
}

func runCheck(t *testing.T, a FieldAction, env Env) []utility.Result {
	t.Helper()
	rows, err := a.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

var resAction, blockAction = FieldAction{ReservationComment}, FieldAction{BlockNote}

// TestReservationCommentCheck: the type through CommentTypesMapping, the location through
// CommentLocationTypesMapping (or from the type when empty), INTERNAL_YN Y/N/empty; unmapped
// type or location = Error; the same comment in OPERA Cloud = Done; not migrated = Waiting; a
// repeated line = Ignore; the alias header is read.
func TestReservationCommentCheck(t *testing.T) {
	cloud := &commentCloud{items: map[string][]cloudComment{"C1": {{"701", "GEN", "RESERVATION", "", "Already there"}}}}
	env := commentEnv(t, resAction, store.EntityReservation, "V5_CONFIRMATION_NO,COMMENT_TYPE,NOTIFICATION_LOCATION,INTERNAL_YN,COMMENTS\n"+
		"V1,RESERVATION,,,New comment\n"+ // 2: GEN @ RESERVATION (location from the type), internal
		"V1,XYZ,,,x\n"+ // 3: unmapped type
		"V1,GEN,,,x\n"+ // 4: GEN as a location: not mapped
		"V1,FIN,BADLOC,,x\n"+ // 5: unmapped location
		"V1,GEN,RESERVATION,maybe,x\n"+ // 6: INTERNAL_YN
		"V1,CCOMMENT,RESERVATION,Y,  already   THERE\n"+ // 7: the cloud's comment
		"V9,GEN,RESERVATION,N,x\n"+ // 8: not migrated
		"V2,FIN,CASHIER,n,Cashier note\n"+ // 9: FIN @ CASHIER, not internal
		"V1,RESERVATION,,,New comment\n", cloud) // 10: repeats 2
	rows := runCheck(t, resAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Error 4:Error 5:Error 6:Error 7:Done 8:Waiting 9:Ready 10:Ignore"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[0].Target != "GEN @ RESERVATION" || rows[0].Reservation != "C1" || rows[7].Target != "FIN @ CASHIER, not internal" {
		t.Errorf("targets = %+v / %+v", rows[0], rows[7])
	}
	if rows[1].Code != "XYZ" || !strings.Contains(rows[2].Problem, "as location") || rows[3].Code != "BADLOC" || rows[4].Code != "maybe" {
		t.Errorf("errors = %+v", rows[1:5])
	}
}

// TestReservationCommentBodyAndPost: the collection's body; post and read-back; an earlier
// comment lost stops the run; a re-run sends nothing.
func TestReservationCommentBodyAndPost(t *testing.T) {
	csv := "CONFIRMATION_NO,COMMENT_TYPE,NOTIFICATION_LOCATION,INTERNAL_YN,COMMENTS\nV1,RESERVATION,,,First\nV2,FIN,CASHIER,N,Second\n"
	cloud := &commentCloud{items: map[string][]cloudComment{"C1": {{"701", "GEN", "RESERVATION", "", "Earlier"}}}}
	env := commentEnv(t, resAction, store.EntityReservation, csv, cloud)
	rows := runCheck(t, resAction, env)
	reqs, err := resAction.Plan(env, rows)
	if err != nil || len(reqs) != 2 {
		t.Fatalf("plan %v %+v", err, reqs)
	}
	want := `{"reservations":[{"comments":[{"comment":{"internal":true,"notificationLocation":"RESERVATION","text":{"value":"First"},"type":"GEN"}}],"hotelId":"HRSSG","reservationIdList":[{"id":"C1","type":"Reservation"}]}]}`
	if string(reqs[0].Body) != want || reqs[0].Path != "/rsv/v1/hotels/HRSSG/reservations/C1" || reqs[0].Operation != "putReservation" {
		t.Errorf("request %s %s\n got %s\nwant %s", reqs[0].Operation, reqs[0].Path, reqs[0].Body, want)
	}
	if !strings.Contains(string(reqs[1].Body), `"internal":false`) || len(cloud.puts) != 0 {
		t.Errorf("second body %s, puts %d", reqs[1].Body, len(cloud.puts))
	}
	if _, err := resAction.Post(context.Background(), env, rows); err != nil || lineStatuses(rows) != "2:Changed 3:Changed" {
		t.Fatalf("post %v: %s", err, lineStatuses(rows))
	}
	if n := len(cloud.items["C1"]); n != 2 || cloud.items["C1"][0].ID != "701" {
		t.Errorf("C1 = %+v", cloud.items["C1"])
	}
	puts := len(cloud.puts)
	rows = runCheck(t, resAction, env)
	resAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Done 3:Done" || len(cloud.puts) != puts {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts)-puts)
	}

	cloud = &commentCloud{items: map[string][]cloudComment{"C1": {{"701", "GEN", "RESERVATION", "", "Earlier"}}}, dropOthers: true}
	env = commentEnv(t, resAction, store.EntityReservation, "CONFIRMATION_NO,COMMENT_TYPE,COMMENTS\nV1,GEN,One\nV1,GEN,Two\n", cloud)
	env.Settings.Workers = 1
	// GEN as a location is unmapped: give the location column.
	env.Rows = csvRows(t, resAction.Input(), "CONFIRMATION_NO,COMMENT_TYPE,NOTIFICATION_LOCATION,COMMENTS\nV1,GEN,RESERVATION,One\nV1,GEN,RESERVATION,Two\n")
	rows = runCheck(t, resAction, env)
	resAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Failed 3:Ready" || !strings.Contains(rows[0].Problem, "id 701") || len(cloud.puts) != 1 {
		t.Errorf("lost: %s %q, %d sent", lineStatuses(rows), rows[0].Problem, len(cloud.puts))
	}
}

// TestBlockNoteCheck: the note type is the same code when OPERA Cloud's block note types hold
// it (no BlockNoteTypesMapping in the folder); another code, or a snapshot without the list, is
// an Error; the same note = Done; not migrated = Waiting.
func TestBlockNoteCheck(t *testing.T) {
	cloud := &commentCloud{items: map[string][]cloudComment{"C1": {{"901", "GEN", "", "Rooming", "List due"}}}}
	env := commentEnv(t, blockAction, store.EntityBlock, "V5_BLOCK_CODE,NOTE_CODE,NOTE_TITLE,NOTES\n"+
		"V1,RES,Billing,All to master\n"+ // 2
		"V1,ZZZ,,x\n"+ // 3: not a block note type
		"V1,gen,rooming, list  DUE\n"+ // 4: the cloud's note
		"V9,GEN,,x\n", cloud) // 5
	rows := runCheck(t, blockAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Error 4:Error 5:Waiting"; got != want {
		// "gen" is not the cloud's code GEN: codes are case-sensitive, so line 4 is an Error.
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[0].Block != "C1" || rows[0].Target != "RES / Billing" || rows[1].Code != "ZZZ" {
		t.Errorf("rows = %+v / %+v", rows[0], rows[1])
	}
	env.Rows = csvRows(t, blockAction.Input(), "BLOCK_CODE,NOTE_CODE,NOTE_TITLE,NOTES\nV1,GEN,Rooming,List  due\n")
	if rows := runCheck(t, blockAction, env); lineStatuses(rows) != "2:Done" {
		t.Errorf("same note: %s", lineStatuses(rows))
	}
	env.Resolver.Catalogue = nil // a snapshot without the block note types proves nothing
	if rows := runCheck(t, blockAction, env); lineStatuses(rows) != "2:Error" {
		t.Errorf("no catalogue: %s", lineStatuses(rows))
	}
}

// TestBlockNoteBodyAndPost: the collection's body (the same as Oracle's sample); post and
// read-back; a re-run sends nothing.
func TestBlockNoteBodyAndPost(t *testing.T) {
	cloud := &commentCloud{items: map[string][]cloudComment{"C1": {{"901", "GEN", "", "Rooming", "List due"}}}}
	env := commentEnv(t, blockAction, store.EntityBlock, "BLOCK_CODE,NOTE_CODE,NOTE_TITLE,NOTES\nV1,RES,Billing,All to master\nV2,GEN,,No title\n", cloud)
	rows := runCheck(t, blockAction, env)
	reqs, err := blockAction.Plan(env, rows)
	if err != nil || len(reqs) != 2 {
		t.Fatalf("plan %v %+v", err, reqs)
	}
	want := `{"blocks":[{"blockIdList":[{"id":"C1","idContext":"OPERA","type":"Block"}],"comments":{"commentInfo":[{"comment":{"commentTitle":"Billing","hotelId":"HRSSG","internal":true,"text":{"value":"All to master"},"type":"RES"}}]},"hotelId":"HRSSG","markAsRecentlyAccessed":false}]}`
	if string(reqs[0].Body) != want || reqs[0].Path != "/blk/v1/hotels/HRSSG/blocks/C1" || reqs[0].Operation != "putBlock" {
		t.Errorf("request %s %s\n got %s\nwant %s", reqs[0].Operation, reqs[0].Path, reqs[0].Body, want)
	}
	if strings.Contains(string(reqs[1].Body), "commentTitle") {
		t.Errorf("empty title sent: %s", reqs[1].Body)
	}
	if _, err := blockAction.Post(context.Background(), env, rows); err != nil || lineStatuses(rows) != "2:Changed 3:Changed" {
		t.Fatalf("post %v: %s", err, lineStatuses(rows))
	}
	puts := len(cloud.puts)
	rows = runCheck(t, blockAction, env)
	blockAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Done 3:Done" || len(cloud.puts) != puts {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts)-puts)
	}
	jobs, _ := env.Store.Jobs(context.Background(), time.Time{}, time.Time{})
	n := 0
	for _, j := range jobs {
		if j.Entity == store.EntityMissingData && j.Step == "block-note" && j.Status == store.Done {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d block-note jobs done", n)
	}
}

// TestFieldGroupsAndOrder: the fields are listed by group after the Update OPERA Cloud tabs (no group);
// the AR fields (phase 44) after Block; the Reservation utilities (phases 41a, 52, a screen of their
// own) come last.
func TestFieldGroupsAndOrder(t *testing.T) {
	var got []string
	for _, a := range List() {
		g := ""
		if t, ok := a.(Templated); ok {
			g = t.Group()
		}
		got = append(got, a.Name()+":"+g)
	}
	if strings.Join(got, " ") != "remove-stamp: ar-accounts: profile-note:Profile profile-address:Profile profile-phone:Profile profile-preference:Profile profile-relationship:Profile profile-negotiated-rate:Profile reservation-comment:Reservation reservation-alert:Reservation reservation-external-reference:Reservation reservation-udf:Reservation reservation-fixed-charge:Reservation linked-reservation:Reservation block-note:Block ar-type:AR ar-note:AR reservation-checkin: reservation-cancel: reservation-share:" {
		t.Errorf("actions = %v", got)
	}
}

// TestResCommentLocationSameCode (phase 24c): a V5 location that is one of OPERA Cloud's four
// (getListOfValues ReservationNoteTypes) is sent as the same code with no mapping entry; another
// code needs one; a snapshot without the list proves nothing, so only explicit entries pass.
func TestResCommentLocationSameCode(t *testing.T) {
	cloud := &commentCloud{items: map[string][]cloudComment{}}
	env := commentEnv(t, resAction, store.EntityReservation, "CONFIRMATION_NO,COMMENT_TYPE,NOTIFICATION_LOCATION,COMMENTS\n"+
		"V1,GEN,IN HOUSE,a\n"+ // 2: same code
		"V1,GEN,GENERAL,b\n"+ // 3: same code
		"V1,GEN,CASHIER,c\n"+ // 4: same code
		"V1,GEN,FRONTDESK,d\n"+ // 5: not a location, no mapping
		"V1,RESERVATION,,e\n"+ // 6: from the type (explicit entries in the shared files)
		"V1,GEN,ACCOUNT,f\n", cloud) // 7: the original tool's entry ACCOUNT -> ACCOUNT: not a location
	rows := runCheck(t, resAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Ready 5:Error 6:Ready 7:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[0].Target != "GEN @ IN HOUSE" || rows[3].Code != "FRONTDESK" || !strings.Contains(rows[5].Problem, `mapped to "ACCOUNT"`) {
		t.Errorf("rows = %+v / %+v / %+v", rows[0], rows[3], rows[5])
	}
	reqs, _ := resAction.Plan(env, rows)
	if !strings.Contains(string(reqs[0].Body), `"notificationLocation":"IN HOUSE"`) {
		t.Errorf("body %s", reqs[0].Body)
	}
	env.Resolver.Catalogue = nil
	if rows := runCheck(t, resAction, env); lineStatuses(rows) != "2:Error 3:Error 4:Error 5:Error 6:Ready 7:Ready" {
		// without the list only explicit entries pass, unchecked (lines 6 and 7)
		t.Errorf("no catalogue: %s", lineStatuses(rows))
	}
}
