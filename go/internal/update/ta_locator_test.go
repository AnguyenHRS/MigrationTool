package update

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/store"
)

// taCloud is a fake OPERA Cloud holding the TA record locators of each reservation in the
// getReservation shape (reservationIdList). A PUT sets the locator it carries; lose makes the
// next PUT apply but answer with a lost connection.
type taCloud struct {
	mu    sync.Mutex
	loc   map[string]string
	puts  []string
	reads int
	lose  bool
}

func (c *taCloud) ReservationForUpdate(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	ids := []map[string]string{{"id": id, "type": "Reservation"}}
	if v := c.loc[id]; v != "" {
		ids = append(ids, map[string]string{"id": v, "type": "TaRecordLocator"})
	}
	return json.Marshal(map[string]any{"reservationIdList": ids})
}

func (c *taCloud) UpdateReservation(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.puts = append(c.puts, string(body))
	var b struct {
		Reservations []struct {
			ReservationIDList []struct{ ID, Type string } `json:"reservationIdList"`
		} `json:"reservations"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, x := range b.Reservations[0].ReservationIDList {
		if x.Type == "TaRecordLocator" {
			c.loc[id] = x.ID
		}
	}
	if c.lose {
		c.lose = false
		return errors.New("connection reset")
	}
	return nil
}

var taAction = FieldAction{ReservationTARecordLocator}

const taHeader = "CONFIRMATION_NO,TA_RECORD_LOCATOR\n"

// TestTALocatorCheckAndBody: Check is offline; empty, too long and a second value for the same
// reservation (case included) are errors, the same value again is a repeat; the body is the user's.
func TestTALocatorCheckAndBody(t *testing.T) {
	cloud := &taCloud{loc: map[string]string{}}
	env := commentEnv(t, taAction, store.EntityReservation, taHeader+
		"V1,YAC/24907493\n"+ // 2
		"V1,YAC/24907493\n"+ // 3: the same again
		"V1,yac/24907493\n"+ // 4: another value for V1 (case only)
		"V1,\n"+ // 5: empty
		"V2,"+strings.Repeat("A", 81)+"\n"+ // 6: too long
		"V2,"+strings.Repeat("B", 80)+"\n"+ // 7: at the limit
		"V9,X1\n", cloud) // 8: not migrated
	rows := runCheck(t, taAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ignore 4:Error 5:Error 6:Error 7:Ready 8:Waiting"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if !strings.Contains(rows[2].Problem, "line 2") || rows[2].Code != "yac/24907493" {
		t.Errorf("row 4 = %+v", rows[2])
	}
	reqs, err := taAction.Plan(env, rows)
	if err != nil || len(reqs) != 2 {
		t.Fatalf("plan %v %d", err, len(reqs))
	}
	want := `{"reservations":[{"hotelId":"HRSSG","reservationIdList":[{"id":"C1","type":"Reservation"},{"id":"YAC/24907493","type":"TaRecordLocator"}]}]}`
	if string(reqs[0].Body) != want || reqs[0].Method != "PUT" || reqs[0].Operation != "putReservation" || reqs[0].Path != "/rsv/v1/hotels/HRSSG/reservations/C1" {
		t.Errorf("request %s %s %s\n got %s\nwant %s", reqs[0].Method, reqs[0].Operation, reqs[0].Path, reqs[0].Body, want)
	}
	if cloud.reads != 0 || len(cloud.puts) != 0 {
		t.Errorf("check or plan called OPERA Cloud: %d reads, %d puts", cloud.reads, len(cloud.puts))
	}
}

// TestTALocatorPost: the post reads each reservation once before sending: empty = Changed, the
// same locator = Done, another one = Differs with the cloud's value; neither sent.
// A re-post sends nothing and reads nothing.
func TestTALocatorPost(t *testing.T) {
	cloud := &taCloud{loc: map[string]string{"C2": "ABC/9"}}
	env := commentEnv(t, taAction, store.EntityReservation, taHeader+"V1,YAC/1\nV2,ABC/9\n", cloud)
	rows := runCheck(t, taAction, env)
	if _, err := taAction.Post(context.Background(), env, rows); err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Changed 3:Done" || len(cloud.puts) != 1 || cloud.reads != 2 || cloud.loc["C1"] != "YAC/1" {
		t.Fatalf("post %s, %d puts, %d reads, cloud %v", got, len(cloud.puts), cloud.reads, cloud.loc)
	}
	reads, puts := cloud.reads, len(cloud.puts)
	rows = runCheck(t, taAction, env)
	taAction.Post(context.Background(), env, rows)
	if got := lineStatuses(rows); got != "2:Done 3:Done" || cloud.reads != reads || len(cloud.puts) != puts {
		t.Errorf("re-post %s, %d reads, %d puts", got, cloud.reads-reads, len(cloud.puts)-puts)
	}

	for _, held := range []string{"OTHER/1", "yac/1"} { // another locator; the same in another case
		other := &taCloud{loc: map[string]string{"C1": held}}
		env = commentEnv(t, taAction, store.EntityReservation, taHeader+"V1,YAC/1\n", other)
		rows = runCheck(t, taAction, env)
		sum, err := taAction.Post(context.Background(), env, rows)
		if err != nil || lineStatuses(rows) != "2:Differs" || rows[0].Cloud != held || len(other.puts) != 0 || other.loc["C1"] != held || sum.Differs != 1 {
			t.Errorf("%s: differs %v: %s, %+v, %d puts, %+v", held, err, lineStatuses(rows), rows[0], len(other.puts), sum)
		}
	}
}

// TestTALocatorLostAnswer: a lost answer is Failed; the next check offers the line again and
// the post reads first: the locator is there, so it is Done and not sent twice.
func TestTALocatorLostAnswer(t *testing.T) {
	cloud := &taCloud{loc: map[string]string{}, lose: true}
	env := commentEnv(t, taAction, store.EntityReservation, taHeader+"V1,YAC/1\n", cloud)
	rows := runCheck(t, taAction, env)
	taAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Failed" || !strings.Contains(rows[0].Problem, "reads OPERA Cloud first") {
		t.Fatalf("lost: %s %q", lineStatuses(rows), rows[0].Problem)
	}
	rows = runCheck(t, taAction, env)
	if lineStatuses(rows) != "2:Ready" {
		t.Fatalf("check after lost answer: %s %q", lineStatuses(rows), rows[0].Problem)
	}
	taAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Done" || len(cloud.puts) != 1 {
		t.Errorf("after lost answer: %s, %d puts", lineStatuses(rows), len(cloud.puts))
	}
}
