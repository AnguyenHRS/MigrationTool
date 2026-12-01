package update

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// linkCloud is a fake OPERA Cloud for the 24f fields: fixed charges, links, profile types,
// relationships and negotiated rates per cloud record.
type linkCloud struct {
	mu       sync.Mutex
	charges  map[string][]ohip.FixedChargeKey
	currency map[string]string
	links    map[string][]string
	types    map[string]string
	rels     map[string][]ohip.RelationshipKey
	neg      map[string][]ohip.NegotiatedKey
	calls    []string // "<op> <path id>" of each write
	refuse   error
}

func newLinkCloud() *linkCloud {
	return &linkCloud{
		charges:  map[string][]ohip.FixedChargeKey{"C1": {{Code: "1000", Start: "2026-12-01", End: "2026-12-03", Frequency: "D", Amount: 10}}},
		currency: map[string]string{"C1": "SGD"},
		links:    map[string][]string{"C1": {"C1"}},
		types:    map[string]string{"C1": "Contact", "C2": "Company", "C3": "Guest"},
		rels:     map[string][]ohip.RelationshipKey{},
		neg:      map[string][]ohip.NegotiatedKey{"C1": {{RatePlan: "AACB", Start: "2026-01-01"}}},
	}
}

func (c *linkCloud) ReservationFixedCharges(_ context.Context, id string) ([]ohip.FixedChargeKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ohip.FixedChargeKey(nil), c.charges[id]...), nil
}

func (c *linkCloud) CreateFixedCharge(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "postFixedCharges "+id)
	var b transform.FixedChargeRequest
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	f := b.FixedCharges
	c.charges[id] = append(c.charges[id], ohip.FixedChargeKey{Code: f.Charge.Transaction.Code, Start: f.Schedule.Start, End: f.Schedule.End, Frequency: f.Schedule.Frequency, Amount: float64(f.Charge.ChargeAmount.Amount)})
	return nil
}

func (c *linkCloud) ReservationCurrency(_ context.Context, id string) (string, error) {
	return c.currency[id], nil
}

func (c *linkCloud) ReservationLinks(_ context.Context, id string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.links[id]...), nil
}

func (c *linkCloud) AddReservationLink(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "postReservationLinks "+id)
	if c.refuse != nil {
		return c.refuse
	}
	var b transform.ReservationLinkBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, r := range b.ReservationIDList { // both sides list each other
		c.links[r.ID] = append(c.links[r.ID], id)
		c.links[id] = append(c.links[id], r.ID)
	}
	return nil
}

func (c *linkCloud) ProfileType(_ context.Context, id string) (string, error) {
	return c.types[id], nil
}

func (c *linkCloud) ProfileRelationships(_ context.Context, id string) ([]ohip.RelationshipKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ohip.RelationshipKey(nil), c.rels[id]...), nil
}

func (c *linkCloud) AddProfileRelationship(_ context.Context, src, tgt string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "postProfileRelationship "+src+"->"+tgt)
	var b transform.RelationshipBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	c.rels[src] = append(c.rels[src], ohip.RelationshipKey{ProfileID: tgt, SourceRelation: b.Relationship.SourceRelation, TargetRelation: b.Relationship.TargetRelation})
	return nil
}

func (c *linkCloud) ProfileNegotiatedRates(_ context.Context, id string) ([]ohip.NegotiatedKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ohip.NegotiatedKey(nil), c.neg[id]...), nil
}

func (c *linkCloud) CreateNegotiatedRates(_ context.Context, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b transform.NegotiatedRatesBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, r := range b.NegotiatedRates {
		for _, p := range r.NegotiatedProfile {
			id := p.ProfileIDList[0].ID
			c.calls = append(c.calls, "postNegotiatedRates "+id)
			for _, i := range p.RateInfoList {
				c.neg[id] = append(c.neg[id], ohip.NegotiatedKey{RatePlan: r.RatePlanCode, Start: i.NewTimeSpan.StartDate, End: i.NewTimeSpan.EndDate})
			}
		}
	}
	return nil
}

// linkEnv: V1 -> C1 and V2 -> C2 are migrated (as reservations or profiles), V3 -> C3 too.
func linkEnv(t *testing.T, a FieldAction, entity, csv string, cloud *linkCloud) Env {
	t.Helper()
	env := commentEnv(t, a, entity, csv, cloud)
	migratedAs(t, env.Store, entity, map[string]string{"V3": "C3"})
	env.Settings.Workers = 1
	return env
}

var fcAction, linkAction, relAction, negAction = FieldAction{ReservationFixedCharge}, FieldAction{LinkedReservation}, FieldAction{ProfileRelationship}, FieldAction{ProfileNegotiatedRate}

// TestReservationFixedCharge: the code through TransactionCodesMapping, O and D only, no
// percentage, CURRENCY the reservation's own (read from OPERA Cloud) or empty; the 17c body (one
// object, no currency). Fixed charges are sent with POST, so the post reads the reservation's
// charges first (phase 55): the same charge there = Done, not sent; a re-run sends nothing.
func TestReservationFixedCharge(t *testing.T) {
	cloud := newLinkCloud()
	env := linkEnv(t, fcAction, store.EntityReservation, "CONFIRMATION_NO,TRX_CODE,BEGIN_DATE,END_DATE,FREQUENCY,QUANTITY,PRICE,CURRENCY,PERCENTAGE,SUPPLEMENT\n"+
		"V1,1001,2026-12-01,2026-12-03,d,2,25.50,,,Late checkout\n"+ // 2: new
		"V1,1000,2026-12-01,2026-12-03,D,,10,sgd,,\n"+ // 3: the cloud's, currency the reservation's
		"V1,1001,2026-12-01,2026-12-03,W,,1,,,\n"+ // 4: weekly
		"V1,1001,2026-12-01,2026-12-03,O,,1,,10,\n"+ // 5: percentage
		"V1,1001,2026-12-01,2026-12-03,O,,1,USD,,\n"+ // 6: another currency
		"V1,9999,2026-12-01,2026-12-03,O,,1,,,\n"+ // 7: unmapped
		"V1,1001,2026-12-05,2026-12-03,O,,1,,,\n", cloud) // 8: end before begin
	rows := runCheck(t, fcAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Error 5:Error 6:Error 7:Error 8:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if !strings.Contains(rows[4].Problem, "the reservation is in SGD") || rows[4].Code != "USD" {
		t.Errorf("currency row = %+v", rows[4])
	}
	reqs, err := fcAction.Plan(env, rows)
	want := `{"fixedCharges":{"charge":{"chargeAmount":{"amount":25.5},"quantity":2,"supplement":"Late checkout","transaction":{"code":"1001"}},"schedule":{"end":"2026-12-03","frequency":"D","start":"2026-12-01"}}}`
	if err != nil || len(reqs) != 2 || string(reqs[0].Body) != want || reqs[0].Path != "/csh/v1/hotels/HRSSG/reservations/C1/fixedCharges" {
		t.Fatalf("plan %v %+v\nwant %s", err, reqs, want)
	}
	fcAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Changed" || rows[1].Status != "Done" || len(cloud.calls) != 1 {
		t.Fatalf("post %s %v", lineStatuses(rows), cloud.calls)
	}
	rows = runCheck(t, fcAction, env)
	fcAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Done" || rows[1].Status != "Done" || len(cloud.calls) != 1 {
		t.Errorf("re-run %s %v", lineStatuses(rows), cloud.calls)
	}
}

// TestReservationFixedChargeChanged: a line whose transaction code the reservation already holds
// with other values is Differs at the post's read and never added beside it (it would bill twice);
// a file that adds one code for two periods posts both (the first one posted is its own line's,
// not a conflict). The check reads nothing.
func TestReservationFixedChargeChanged(t *testing.T) {
	cloud := newLinkCloud()
	env := linkEnv(t, fcAction, store.EntityReservation, "CONFIRMATION_NO,TRX_CODE,BEGIN_DATE,END_DATE,FREQUENCY,QUANTITY,PRICE,CURRENCY,PERCENTAGE,SUPPLEMENT\n"+
		"V1,1000,2026-12-01,2026-12-03,D,,12,,,\n"+ // 2: the cloud has 1000 at 10
		"V1,1001,2026-12-01,2026-12-01,O,,5,,,\n"+ // 3: new code, first period
		"V1,1001,2026-12-03,2026-12-03,O,,5,,,\n", cloud) // 4: same code, second period
	rows := runCheck(t, fcAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Ready"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	fcAction.Post(context.Background(), env, rows)
	if got := lineStatuses(rows); got != "2:Differs 3:Changed 4:Changed" || len(cloud.calls) != 2 {
		t.Fatalf("post %s %v", got, cloud.calls)
	}
	if rows[0].Cloud != "1000 D 2026-12-01..2026-12-03 10" || rows[0].Severity != "error" {
		t.Errorf("differs row = %+v", rows[0])
	}
	rows = runCheck(t, fcAction, env)
	fcAction.Post(context.Background(), env, rows)
	if got := lineStatuses(rows); got != "2:Differs 3:Done 4:Done" || len(cloud.calls) != 2 || rows[1].Problem != "sent by an earlier run" {
		t.Errorf("re-run %s %v", got, cloud.calls)
	}
}

// TestLinkedReservation: the other reservation's cloud ID from the job store (not there =
// Waiting, a second V5 ID); itself = Error; Oracle's sample body sent to the other reservation's
// path. Links are sent with POST, so the post reads the reservation first (phase 55): already
// linked = Done, not sent; a re-run sends nothing.
func TestLinkedReservation(t *testing.T) {
	cloud := newLinkCloud()
	env := linkEnv(t, linkAction, store.EntityReservation, "CONFIRMATION_NO,LINK_TO_CONFIRMATION_NO\n"+
		"V1,V2\n"+ // 2: new link C1 -> C2
		"V1,V9\n"+ // 3: V9 not migrated
		"V1,V1\n"+ // 4: itself
		"V9,V2\n", cloud) // 5: own not migrated
	cloud.links["C1"] = append(cloud.links["C1"], "C3")
	env.Rows = append(env.Rows, csvRows(t, linkAction.Input(), "CONFIRMATION_NO,LINK_TO_CONFIRMATION_NO\nV1,V3\n")[0])
	env.Rows[len(env.Rows)-1].Line = 6 // 6: already linked to C3
	rows := runCheck(t, linkAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Waiting 4:Error 5:Waiting 6:Ready"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if !strings.Contains(rows[1].Problem, "V9 (LINK_TO_CONFIRMATION_NO)") || rows[1].Severity != transform.SeverityPending {
		t.Errorf("waiting row = %+v", rows[1])
	}
	reqs, _ := linkAction.Plan(env, rows)
	want := `{"linkToReservationId":{"id":"C2","type":"Reservation"},"reservationIdList":[{"id":"C1","type":"Reservation"}],"responseInstruction":{"fetchLinkedReservations":true}}`
	if len(reqs) != 2 || string(reqs[0].Body) != want || reqs[0].Path != "/rsv/v1/hotels/HRSSG/reservations/linkedReservations/C2" || reqs[0].Operation != "postReservationLinks" {
		t.Fatalf("plan %+v\nwant %s", reqs, want)
	}
	linkAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Changed" || rows[4].Status != "Done" || strings.Join(cloud.calls, ",") != "postReservationLinks C2" {
		t.Fatalf("post %s %v", lineStatuses(rows), cloud.calls)
	}
	rows = runCheck(t, linkAction, env)
	linkAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Done" || len(cloud.calls) != 1 {
		t.Errorf("re-run %s %v", lineStatuses(rows), cloud.calls)
	}
}

// TestProfileRelationship: the other profile from the job store (not there = Waiting); the
// two profiles' types read from OPERA Cloud give the pair (contact CONTACT <-> company ACCOUNT);
// a TARGET_RELATION that is not the pair's other side, or a pair OPERA does not have for these
// types, = Error; the hotel's body sent to the source->target path; a re-run sends nothing.
func TestProfileRelationship(t *testing.T) {
	cloud := newLinkCloud()
	env := linkEnv(t, relAction, store.EntityProfile, "NAME_ID,TARGET_V5_PROFILE_ID,SOURCE_RELATION,TARGET_RELATION,PRIMARY_YN\n"+
		"V1,V2,CONTACT,,Y\n"+ // 2: contact C1 -> company C2: CONTACT/ACCOUNT
		"V1,V2,CONTACT,CLIENT,\n"+ // 3: the same relationship as line 2 (another TARGET_RELATION)
		"V1,V3,CONTACT,,\n"+ // 4: C3 is a guest: no CONTACT pair to a guest
		"V1,V9,CONTACT,,\n"+ // 5: not migrated
		"V1,V1,CONTACT,,\n", cloud) // 6: itself
	env.Resolver.Catalogue = prefCatalogue(t)
	rows := runCheck(t, relAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ignore 4:Error 5:Waiting 6:Error"; got != want {
		t.Fatalf("statuses = %s, want %s (%+v)", got, want, rows)
	}
	if rows[0].Target != "CONTACT/ACCOUNT with Company C2" || !strings.Contains(rows[2].Problem, "no relationship CONTACT from a Contact profile to a Guest profile") {
		t.Errorf("rows = %+v / %+v", rows[0], rows[2])
	}
	other := linkEnv(t, relAction, store.EntityProfile, "NAME_ID,TARGET_V5_PROFILE_ID,SOURCE_RELATION,TARGET_RELATION\nV1,V2,CONTACT,CLIENT\n", newLinkCloud())
	other.Resolver.Catalogue = env.Resolver.Catalogue
	if r := runCheck(t, relAction, other); r[0].Status != "Error" || !strings.Contains(r[0].Problem, "is ACCOUNT in OPERA Cloud, not CLIENT") {
		t.Errorf("wrong other side: %+v", r[0])
	}
	reqs, err := relAction.Plan(env, rows)
	want := `{"relationship":{"primary":"true","targetProfileType":"Company","sourceRelation":"CONTACT","targetRelation":"ACCOUNT"}}`
	if err != nil || len(reqs) != 1 || string(reqs[0].Body) != want || reqs[0].Path != "/crm/v1/profiles/C1/relationships/C2" {
		t.Fatalf("plan %v %+v\nwant %s", err, reqs, want)
	}
	relAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Changed" || strings.Join(cloud.calls, ",") != "postProfileRelationship C1->C2" {
		t.Fatalf("post %s %v", lineStatuses(rows), cloud.calls)
	}
	rows = runCheck(t, relAction, env)
	relAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Done" || len(cloud.calls) != 1 {
		t.Errorf("re-run %s %v", lineStatuses(rows), cloud.calls)
	}
}

// TestProfileNegotiatedRate: the rate plan through RatePlanMapping, dates, an open end, ORDER_BY
// sent as negotiatedRateOrder only when given; the 17g body. Sent with POST, so the post reads
// the profile first (phase 55): the same link = Done, not sent; a re-run sends nothing.
func TestProfileNegotiatedRate(t *testing.T) {
	cloud := newLinkCloud()
	env := linkEnv(t, negAction, store.EntityProfile, "NAME_ID,RATE_CODE,BEGIN_DATE,END_DATE,ORDER_BY\n"+
		"V1,AAC,2026-01-01,2026-12-31,\n"+ // 2: new
		"V1,AACB,2026-01-01,,\n"+ // 3: the cloud's (open end)
		"V1,AAC,2027-01-01,,2\n"+ // 4: new, with an order
		"V1,NOPE,2026-01-01,,\n"+ // 5: unmapped
		"V1,AAC,01/01/2026,,\n"+ // 6: date
		"V1,AAC,2026-01-01,,x\n", cloud) // 7: order
	rows := runCheck(t, negAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Ready 5:Error 6:Error 7:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	reqs, _ := negAction.Plan(env, rows)
	want := `{"negotiatedRates":[{"negotiatedProfile":[{"profileIdList":[{"id":"C1","type":"Profile"}],"rateInfoList":[{"newTimeSpan":{"endDate":"2026-12-31","startDate":"2026-01-01"}}]}],"ratePlanCode":"AAC"}]}`
	if len(reqs) != 3 || string(reqs[0].Body) != want || reqs[0].Path != "/rtp/v1/hotels/HRSSG/negotiatedRates" {
		t.Fatalf("plan %+v\nwant %s", reqs, want)
	}
	if !strings.Contains(string(reqs[2].Body), `"negotiatedRateOrder":2`) || strings.Contains(string(reqs[2].Body), "endDate") {
		t.Errorf("third body %s", reqs[2].Body)
	}
	negAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Changed 3:Done 4:Changed 5:Error 6:Error 7:Error" || len(cloud.calls) != 2 {
		t.Fatalf("post %s %v", lineStatuses(rows), cloud.calls)
	}
	rows = runCheck(t, negAction, env)
	negAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Done" || rows[2].Status != "Done" || len(cloud.calls) != 2 {
		t.Errorf("re-run %s %v", lineStatuses(rows), cloud.calls)
	}
}
