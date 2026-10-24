package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// stayXML is a synthetic V5 stay (no real data): guest 1091756 and company 1262701.
const stayXML = `<?xml version = '1.0' encoding = 'UTF-8'?>
<Stay xmlns="stay.fidelio.3.0">
   <HotelReference><hotelCode>KIJKT1</hotelCode></HotelReference>
   <resortBookNo>2104493</resortBookNo><pmsGuestId>1091756</pmsGuestId>
   <actualArrivalDate>2020-02-09T00:00:00.000</actualArrivalDate><actualDepartureDate>2020-02-11T00:00:00.000</actualDepartureDate>
   <bookDate>2020-01-17T00:00:00.000</bookDate><compYN>N</compYN><adults>2</adults><children>0</children>
   <pmsRoomCategory>A1K</pmsRoomCategory><roomNumber>0501</roomNumber><pmsRateCode>CR5AB</pmsRateCode>
   <pmsRate currencyCode="IDR"><valueNum>1363636</valueNum></pmsRate><pmsCurrencyCode>IDR</pmsCurrencyCode>
   <sourceCode>DIR</sourceCode><marketCode>CCR</marketCode><pmsCompanyId>1262701</pmsCompanyId><channel>WWW</channel>
   <paymentMethod>CA</paymentMethod><totalRevenue>1363636</totalRevenue><roomRevenue>1363636</roomRevenue>
   <DailyRevenues><DailyRevenue><trxDate>2020-02-09</trxDate><folioWindow>1</folioWindow><revenueType>001</revenueType><Amount currencyCode="IDR"><valueNum>1363636</valueNum></Amount></DailyRevenue></DailyRevenues>
   <resortLegNo>1</resortLegNo><reservationID>2104493</reservationID><mfConfirmationLegNo>1</mfConfirmationLegNo>
   <reservationStatus>CHECKED OUT</reservationStatus>
   <DailyRates><DailyRate><trxDate>2020-02-09</trxDate><pmsRateCode>CR5AB</pmsRateCode><marketCode>CCR</marketCode><pmsRate currencyCode="IDR"><valueNum>1363636</valueNum></pmsRate><roomNumber>0501</roomNumber><pseudoRoom>0</pseudoRoom><pmsRoomCategory>A1K</pmsRoomCategory></DailyRate></DailyRates>
</Stay>`

func stayFile(t *testing.T) []string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "kijkt1.stay.1.xml")
	if err := os.WriteFile(f, []byte(stayXML), 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{f}
}

// stayPostOptions map the stay's codes explicitly (no catalogue).
func stayPostOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	o := postOptions(t, st, cloud)
	dir := t.TempDir()
	for name, collection := range map[string]string{
		"RoomTypesMapping": `{"KING":["A1K"]}`, "RoomsMapping": `{"101":["0501"]}`, "RatePlanMapping": `{"BAR":["CR5AB"]}`,
		"MarketCodesMapping": `{"LEI":["CCR"]}`, "SourceCodesMapping": `{"WEB":["DIR"]}`, "BookingMediumMapping": `{"WWW":["WWW"]}`,
		"PaymentTypesMapping": `{"CA":["CA"]}`, "RevenueBucketCodesMapping": `{"RM":["001"]}`,
	} {
		os.WriteFile(filepath.Join(dir, name+".json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":`+collection+`}`), 0o644)
	}
	set, err := mapping.Load(dir)
	if err != nil || len(set.Problems) > 0 {
		t.Fatal(err, set.Problems)
	}
	o.Reservation.Resolver = transform.Resolver{Mapping: set}
	return o
}

// doneProfile records a V5 profile as posted with this cloud ID.
func doneProfile(t *testing.T, st *store.Store, v5, cloudID string) {
	t.Helper()
	ctx := context.Background()
	j, err := st.Enqueue(ctx, store.EntityProfile, v5, store.StepCreate, "p.xml", "h")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, cloudID)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestStayPost (phase 12): a stay waits until its guest and company have cloud IDs; then it is
// posted once (search first), a re-run sends nothing and a fresh store finds it by its
// confirmation number.
func TestStayPost(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	files := stayFile(t)
	st := openStore(t, filepath.Join(dir, "a", "store.db"))

	res, err := Post(ctx, files, stayPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if *res.Stays != (ResCounts{Waiting: 1}) || len(cloud.stayBodies) != 0 || !hasProblem(res.Problems, "waits for profile(s) without a cloud ID: 1091756, 1262701") {
		t.Fatalf("%+v; %v", res.Stays, res.Problems)
	}

	doneProfile(t, st, "1091756", "7001")
	doneProfile(t, st, "1262701", "7002")
	res, _ = Post(ctx, files, stayPostOptions(t, st, cloud))
	if *res.Stays != (ResCounts{Created: 1}) || len(cloud.stayBodies) != 1 || cloud.stayFinds != 1 || res.Files[files[0]] != FileSuccess {
		t.Fatalf("%+v, %d posts %d finds; %v", res.Stays, len(cloud.stayBodies), cloud.stayFinds, errorsOf(res.Problems))
	}
	body := cloud.stayBodies[0]
	for _, want := range []string{`"guestNameId":"7001"`, `"companyId":"7002"`, `"confirmationNumber":"2104493"`, `"revenueBucketCode":"RM"`, `"roomType":"KING"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s: %s", want, body)
		}
	}
	if j, _, _ := st.Get(ctx, store.EntityStay, "2104493.1", store.StepCreate); j.Status != store.Done || j.DstID != "S1" {
		t.Errorf("stay job %+v", j)
	}

	again, _ := Post(ctx, files, stayPostOptions(t, st, cloud))
	if *again.Stays != (ResCounts{Skipped: 1}) || len(cloud.stayBodies) != 1 {
		t.Errorf("re-run %+v, %d posts", again.Stays, len(cloud.stayBodies))
	}

	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	doneProfile(t, fresh, "1091756", "7001")
	doneProfile(t, fresh, "1262701", "7002")
	lost, _ := Post(ctx, files, stayPostOptions(t, fresh, cloud))
	if *lost.Stays != (ResCounts{Matched: 1}) || len(cloud.stayBodies) != 1 {
		t.Errorf("fresh store %+v, %d posts", lost.Stays, len(cloud.stayBodies))
	}
}

// TestStayLostAnswer: a post whose answer is lost is found by the search right after; a
// refusal fails the job, and the next run tries it again.
func TestStayLostAnswer(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.stayErr = func(n int) (error, bool) {
		if n == 1 {
			return errors.New("timeout"), true
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	doneProfile(t, st, "1091756", "7001")
	doneProfile(t, st, "1262701", "7002")
	res, _ := Post(ctx, stayFile(t), stayPostOptions(t, st, cloud))
	if *res.Stays != (ResCounts{Created: 1}) || len(cloud.stayBodies) != 1 {
		t.Errorf("lost answer: %+v, %d posts; %v", res.Stays, len(cloud.stayBodies), res.Problems)
	}

	refused := newFakeCloud()
	refused.stayErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postStayRecord", Status: 400, Detail: "rate code not found"}, false
		}
		return nil, false
	}
	st2 := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	doneProfile(t, st2, "1091756", "7001")
	doneProfile(t, st2, "1262701", "7002")
	files := stayFile(t)
	if r, _ := Post(ctx, files, stayPostOptions(t, st2, refused)); *r.Stays != (ResCounts{Failed: 1}) {
		t.Errorf("refused: %+v", r.Stays)
	}
	if r, _ := Post(ctx, files, stayPostOptions(t, st2, refused)); *r.Stays != (ResCounts{Created: 1}) || len(refused.stayBodies) != 2 {
		t.Errorf("retry: %+v, %d posts", r.Stays, len(refused.stayBodies))
	}
}

// TestStayDryRun: the dry run plans the stay once its profiles exist, else lists it waiting.
func TestStayDryRun(t *testing.T) {
	files := stayFile(t)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := options(t, 2, st)
	o.Reservation.Resolver = stayPostOptions(t, st, newFakeCloud()).Reservation.Resolver
	p, err := BuildPlan(context.Background(), files, o)
	if err != nil || *p.Stays != (Counts{Waiting: 1}) || len(p.Waiting) != 1 {
		t.Fatalf("%+v %v %v", p.Stays, p.Waiting, err)
	}
	doneProfile(t, st, "1091756", "7001")
	doneProfile(t, st, "1262701", "7002")
	p, _ = BuildPlan(context.Background(), files, o)
	if *p.Stays != (Counts{Planned: 1}) || len(p.Requests) != 1 || p.Requests[0].Operation != "postStayRecord" {
		t.Errorf("%+v %+v; %v", p.Stays, p.Requests, p.Problems)
	}
}

// TestStayNoID: a 201 that names no record (UAT's Location ends in "v1") takes the record ID
// from the search by confirmation number.
func TestStayNoID(t *testing.T) {
	cloud := newFakeCloud()
	cloud.stayNoID = true
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	doneProfile(t, st, "1091756", "7001")
	doneProfile(t, st, "1262701", "7002")
	res, _ := Post(context.Background(), stayFile(t), stayPostOptions(t, st, cloud))
	j, _, _ := st.Get(context.Background(), store.EntityStay, "2104493.1", store.StepCreate)
	if *res.Stays != (ResCounts{Created: 1}) || j.DstID != "S1" || len(errorsOf(res.Problems)) != 0 {
		t.Errorf("%+v, job %+v; %v", res.Stays, j, res.Problems)
	}
}
