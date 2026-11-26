package update

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// resCloud is a fake OPERA Cloud for the reservation parts of phase 24d: alerts (with ids),
// external references and UDFs of each reservation, in the getReservation shape. An update
// body adds its alert or reference, or sets its UDF (numeric values as JSON numbers);
// dropOthers makes the PUT lose every earlier alert.
type resCloud struct {
	mu         sync.Mutex
	res        map[string]*resParts
	puts       []string
	nextID     int
	dropOthers bool
}

type resParts struct {
	alerts []map[string]any
	refs   []map[string]any
	char   []map[string]any
	num    []map[string]any
	date   []map[string]any
}

func (c *resCloud) get(id string) *resParts {
	if c.res[id] == nil {
		c.res[id] = &resParts{}
	}
	return c.res[id]
}

func (c *resCloud) ReservationForUpdate(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.get(id)
	return json.Marshal(map[string]any{"alerts": p.alerts, "externalReferences": p.refs,
		"userDefinedFields": map[string]any{"characterUDFs": p.char, "numericUDFs": p.num, "dateUDFs": p.date}})
}

func setUDF(list []map[string]any, name string, value any) []map[string]any {
	for _, u := range list {
		if u["name"] == name {
			u["value"] = value
			return list
		}
	}
	return append(list, map[string]any{"name": name, "value": value})
}

func (c *resCloud) UpdateReservation(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.puts = append(c.puts, string(body))
	var b struct {
		Reservations []struct {
			Alerts             []map[string]any `json:"alerts"`
			ExternalReferences []map[string]any `json:"externalReferences"`
			UserDefinedFields  struct {
				CharacterUDFs []map[string]any `json:"characterUDFs"`
				NumericUDFs   []map[string]any `json:"numericUDFs"`
				DateUDFs      []map[string]any `json:"dateUDFs"`
			} `json:"userDefinedFields"`
		} `json:"reservations"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	p, r := c.get(id), b.Reservations[0]
	if c.dropOthers {
		p.alerts = nil
	}
	for _, a := range r.Alerts {
		c.nextID++
		a["id"] = fmt.Sprint(500 + c.nextID)
		p.alerts = append(p.alerts, a)
	}
	p.refs = append(p.refs, r.ExternalReferences...)
	for _, u := range r.UserDefinedFields.CharacterUDFs {
		p.char = setUDF(p.char, u["name"].(string), u["value"])
	}
	for _, u := range r.UserDefinedFields.NumericUDFs {
		p.num = setUDF(p.num, u["name"].(string), u["value"])
	}
	for _, u := range r.UserDefinedFields.DateUDFs {
		p.date = setUDF(p.date, u["name"].(string), u["value"])
	}
	return nil
}

var alertAction, extRefAction, udfAction = FieldAction{ReservationAlert}, FieldAction{ReservationExternalReference}, FieldAction{ReservationUDF}

// partsCloud: C1 holds an alert, three references (OPERA, PMSID, SYNXIS) and UDFs of each kind.
func partsCloud() *resCloud {
	return &resCloud{res: map[string]*resParts{"C1": {
		alerts: []map[string]any{{"id": "401", "code": "VCH", "area": "Reservation", "description": "Voucher received"}},
		refs:   []map[string]any{{"idContext": "OPERA", "id": "C1"}, {"idContext": "PMSID", "id": "V1"}, {"idContext": "SYNXIS", "id": "AB12"}},
		char:   []map[string]any{{"name": "UDFC14", "value": "HRSSG-V1"}, {"name": "UDFC23", "value": "5040121077"}},
		num:    []map[string]any{{"name": "UDFN01", "value": 3}},
		date:   []map[string]any{{"name": "UDFD01", "value": "2026-12-24"}},
	}}}
}

// TestReservationAlertCheckAndBody: the code through AlertsMapping, the area through the
// migration's area names (empty = Reservation, unknown = Error); the same alert = Done; the
// body is the collection's without its reservation-level flags.
func TestReservationAlertCheckAndBody(t *testing.T) {
	cloud := partsCloud()
	env := commentEnv(t, alertAction, store.EntityReservation, "CONFIRMATION_NO,ALERT_CODE,AREA,DESCRIPTION\n"+
		"V1,PARK,,Parking paid\n"+ // 2: Reservation by default
		"V1,PARK,CHECK-IN,Parking paid\n"+ // 3: CheckIn
		"V1,PARK,LOBBY,x\n"+ // 4: unknown area
		"V1,ZZZ,,x\n"+ // 5: unmapped
		"V1,VCH,reservation,  voucher RECEIVED\n"+ // 6: the cloud's alert
		"V9,PARK,,x\n", cloud) // 7: not migrated
	rows := runCheck(t, alertAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Error 5:Error 6:Done 7:Waiting"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[0].Target != "PARK @ Reservation" || rows[1].Target != "PARK @ CheckIn" || rows[2].Code != "LOBBY" || rows[3].Code != "ZZZ" {
		t.Errorf("rows = %+v", rows[:4])
	}
	reqs, err := alertAction.Plan(env, rows)
	if err != nil || len(reqs) != 2 {
		t.Fatalf("plan %v %d", err, len(reqs))
	}
	want := `{"reservations":[{"alerts":[{"area":"Reservation","code":"PARK","description":"Parking paid","printerNotification":false,"screenNotification":true}],"hotelId":"HRSSG","reservationIdList":[{"id":"C1","type":"Reservation"}]}]}`
	if string(reqs[0].Body) != want || reqs[0].Operation != "putReservation" || reqs[0].Path != "/rsv/v1/hotels/HRSSG/reservations/C1" {
		t.Errorf("request %s %s\n got %s\nwant %s", reqs[0].Operation, reqs[0].Path, reqs[0].Body, want)
	}
	for _, flag := range []string{"preRegistered", "allowMobileCheckout", "customReference"} {
		if strings.Contains(string(reqs[0].Body), flag) {
			t.Errorf("%s sent", flag)
		}
	}
	if len(cloud.puts) != 0 {
		t.Error("a check or plan sent a request")
	}
}

// TestReservationAlertPostLostStops: post and read-back; an earlier alert lost fails the line and
// stops the run; a re-run sends nothing.
func TestReservationAlertPostLostStops(t *testing.T) {
	cloud := partsCloud()
	env := commentEnv(t, alertAction, store.EntityReservation, "CONFIRMATION_NO,ALERT_CODE,AREA,DESCRIPTION\nV1,PARK,,One\nV1,PARK,,Two\n", cloud)
	env.Settings.Workers = 1
	rows := runCheck(t, alertAction, env)
	alertAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Changed 3:Changed" || len(cloud.res["C1"].alerts) != 3 {
		t.Fatalf("post: %s, alerts %v", lineStatuses(rows), cloud.res["C1"].alerts)
	}
	puts := len(cloud.puts)
	rows = runCheck(t, alertAction, env)
	alertAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Done 3:Done" || len(cloud.puts) != puts {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts)-puts)
	}

	cloud = partsCloud()
	cloud.dropOthers = true
	env = commentEnv(t, alertAction, store.EntityReservation, "CONFIRMATION_NO,ALERT_CODE,AREA,DESCRIPTION\nV1,PARK,,One\nV1,PARK,,Two\n", cloud)
	env.Settings.Workers = 1
	rows = runCheck(t, alertAction, env)
	alertAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Failed 3:Ready" || !strings.Contains(rows[0].Problem, "id 401") || len(cloud.puts) != 1 {
		t.Errorf("lost: %s %q, %d sent", lineStatuses(rows), rows[0].Problem, len(cloud.puts))
	}
}

// TestReservationExternalReference: one reference per type: same type and value = Done, another
// value = Differs (OPERA's beside the CSV's, never sent); PMSID and OPERA refused; a new type is
// added with the collection's body; the earlier references stay; a re-run sends nothing.
func TestReservationExternalReference(t *testing.T) {
	cloud := partsCloud()
	env := commentEnv(t, extRefAction, store.EntityReservation, "V5_CONFIRMATION_NO,EXT_REF_TYPE,EXT_REF\n"+
		"V1,GUESTID,76706SF\n"+ // 2: new type
		"V1,synxis,AB12\n"+ // 3: same type and value
		"V1,SYNXIS,ZZ99\n"+ // 4: another value
		"V1,PMSID,V1\n"+ // 5: the tool's
		"V1,OPERA,C1\n"+ // 6: OPERA's
		"V1,GUESTID,\n", cloud) // 7: empty
	rows := runCheck(t, extRefAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Done 4:Differs 5:Error 6:Error 7:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[2].Cloud != "AB12" || rows[2].Code != "ZZ99" || rows[3].Code != "PMSID" {
		t.Errorf("rows = %+v / %+v", rows[2], rows[3])
	}
	reqs, _ := extRefAction.Plan(env, rows)
	want := `{"reservations":[{"externalReferences":[{"id":"76706SF","idContext":"GUESTID"}],"hotelId":"HRSSG","reservationIdList":[{"id":"C1","type":"Reservation"}]}]}`
	if len(reqs) != 1 || string(reqs[0].Body) != want {
		t.Fatalf("plan %+v\nwant %s", reqs, want)
	}
	sum, err := extRefAction.Post(context.Background(), env, rows)
	if err != nil || lineStatuses(rows) != "2:Changed 3:Done 4:Differs 5:Error 6:Error 7:Error" || len(cloud.puts) != 1 || sum.Differs != 1 {
		t.Fatalf("post %v: %s, %d sent, %+v", err, lineStatuses(rows), len(cloud.puts), sum)
	}
	if len(cloud.res["C1"].refs) != 4 {
		t.Errorf("refs = %v", cloud.res["C1"].refs)
	}
	rows = runCheck(t, extRefAction, env)
	extRefAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Done" || len(cloud.puts) != 1 {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts))
	}
}

// TestReservationUDF: character, numeric and date UDFs; the same value = Done (a number compared
// as a number, a date as a date), another value = Differs and never sent, an empty UDF = Ready;
// UDFC14/15, unknown names, an empty value, a number or date that is not one = Error; each kind
// in its own list, a number as a JSON number.
func TestReservationUDF(t *testing.T) {
	cloud := partsCloud()
	env := commentEnv(t, udfAction, store.EntityReservation, "CONFIRMATION_NO,UDF_NAME,UDF_VALUE\n"+
		"V1,UDFC30,Gold guest\n"+ // 2: empty in OPERA
		"V1,udfc23,5040121077\n"+ // 3: same
		"V1,UDFC23,999\n"+ // 4: another value
		"V1,UDFN01,3.0\n"+ // 5: same number
		"V1,UDFN02,12.5\n"+ // 6: new number
		"V1,UDFD01,2026-12-24\n"+ // 7: same date
		"V1,UDFD02,2027-01-31\n"+ // 8: new date
		"V1,UDFC14,x\n"+ // 9: stamp
		"V1,UDFX01,x\n"+ // 10: unknown
		"V1,UDFD21,2027-01-01\n"+ // 11: out of range
		"V1,UDFN03,abc\n"+ // 12: not a number
		"V1,UDFD03,31/01/2027\n"+ // 13: not a date
		"V1,UDFC31,\n", cloud) // 14: empty value
	rows := runCheck(t, udfAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Done 4:Differs 5:Done 6:Ready 7:Done 8:Ready 9:Error 10:Error 11:Error 12:Error 13:Error 14:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[2].Cloud != "5040121077" || rows[2].Code != "999" || !strings.Contains(rows[7].Problem, "stamp") {
		t.Errorf("rows = %+v / %+v", rows[2], rows[7])
	}
	reqs, _ := udfAction.Plan(env, rows)
	if len(reqs) != 3 {
		t.Fatalf("%d requests", len(reqs))
	}
	for i, want := range []string{
		`{"reservations":[{"hotelId":"HRSSG","reservationIdList":[{"id":"C1","type":"Reservation"}],"userDefinedFields":{"characterUDFs":[{"name":"UDFC30","value":"Gold guest"}]}}]}`,
		`{"reservations":[{"hotelId":"HRSSG","reservationIdList":[{"id":"C1","type":"Reservation"}],"userDefinedFields":{"numericUDFs":[{"name":"UDFN02","value":12.5}]}}]}`,
		`{"reservations":[{"hotelId":"HRSSG","reservationIdList":[{"id":"C1","type":"Reservation"}],"userDefinedFields":{"dateUDFs":[{"name":"UDFD02","value":"2027-01-31"}]}}]}`,
	} {
		if string(reqs[i].Body) != want {
			t.Errorf("body %d\n got %s\nwant %s", i, reqs[i].Body, want)
		}
	}
	sum, err := udfAction.Post(context.Background(), env, rows)
	if err != nil || sum.Changed != 3 || sum.Differs != 1 || len(cloud.puts) != 3 {
		t.Fatalf("post %v %+v, %d sent: %s", err, sum, len(cloud.puts), lineStatuses(rows))
	}
	for _, p := range cloud.puts {
		if strings.Contains(p, "UDFC23") {
			t.Error("the Differs UDF was sent")
		}
	}
	rows = runCheck(t, udfAction, env)
	udfAction.Post(context.Background(), env, rows)
	if len(cloud.puts) != 3 || rows[0].Status != "Done" || rows[4].Status != "Done" || rows[6].Status != "Done" {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts))
	}
}

// TestParseCloudResParts reads the three parts from a getReservation answer saved on UAT
// (runs/update-19c/res-915949.json, shortened).
func TestParseCloudResParts(t *testing.T) {
	raw := `{"alerts":[{"code":"ALERT","area":"Reservation","description":"Paid","id":"183156"}],
	"externalReferences":[{"id":"26746826","idExtension":1,"idContext":"OPERA"},{"id":"1037037685","idExtension":1,"idContext":"PMSID"}],
	"userDefinedFields":{"characterUDFs":[{"name":"UDFC14","value":"HRSSG-1037037685"}],"numericUDFs":[{"name":"udfn01","value":7}]}}`
	p, err := transform.ParseCloudResParts(json.RawMessage(raw))
	if err != nil || len(p.Alerts) != 1 || p.Alerts[0].ID != "183156" || len(p.ExtRefs) != 2 || p.ExtRefs[1].Context != "PMSID" ||
		len(p.UDFs) != 2 || p.UDFs[1].Name != "UDFN01" || p.UDFs[1].Value != "7" {
		t.Errorf("%v %+v", err, p)
	}
}

// A reservation file names its reservation by CONFIRMATION_NO, the PMSID (phase 37h): a file with
// only RESV_NAME_ID, another series, is refused rather than read as confirmations.
func TestReservationFileNeedsConfirmation(t *testing.T) {
	for _, act := range []FieldAction{alertAction, extRefAction, udfAction, resAction, fcAction, linkAction} {
		in := act.Input()
		_, err := csvin.ReadAliased(strings.NewReader("RESV_NAME_ID,X\n1,2\n"), in.RequiredColumns(), in.Aliases)
		if err == nil || !strings.Contains(err.Error(), "CONFIRMATION_NO") {
			t.Errorf("%s: err = %v, want a missing CONFIRMATION_NO", act.F.Name, err)
		}
	}
}
