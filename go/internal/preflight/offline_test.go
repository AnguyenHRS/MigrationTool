package preflight

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/transform"
)

const (
	mappingDir  = "../../../mapping"
	testdataDir = "../../../testdata"
)

// testOptions: the real mapping files and the reference catalogue, with a preference list
// where EXB is in two cloud groups (the reference catalogue has no group data).
func testOptions(t *testing.T) Options {
	t.Helper()
	return testOptionsWith(t, nil)
}

// testOptionsWith is testOptions with catalogue files replaced (file name -> JSON).
func testOptionsWith(t *testing.T, lists map[string]string) Options {
	t.Helper()
	set, err := mapping.Load(mappingDir)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files, err := filepath.Glob(filepath.Join(testdataDir, "catalogue", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, filepath.Base(f)), string(data))
	}
	writeFile(t, filepath.Join(dir, "preferences.json"), `{"items": [
	  {"code": "EXB", "description": "", "group": "ROOM FEATURES"},
	  {"code": "EXB", "description": "", "group": "SPECIALS"},
	  {"code": "NS", "description": "", "group": "SMOKING"}
	], "list": "preferences", "source": "cloud"}`)
	for name, data := range lists {
		writeFile(t, filepath.Join(dir, name), data)
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Bangkok")
	if err != nil {
		t.Fatal(err)
	}
	res := transform.Resolver{Mapping: set, Catalogue: cat}
	s := config.DefaultSettings()
	return Options{
		Profile: transform.ProfileOptions{Resolver: res, HotelID: "AJM", Location: loc},
		Reservation: transform.ReservationOptions{
			Resolver: res, HotelID: "AJM", Location: loc, BucketAges: s.BucketAges(),
			SkipSystemComments: s.SkipSystemComments,
			HasToken:           func(rid, last4 string) bool { return rid == "100" && last4 == "1111" },
		},
		Block: transform.BlockOptions{Resolver: res, HotelID: "AJM"},
	}
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func guestXML(id, extra string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="GUEST">` + extra +
		`<primaryLanguageID>E</primaryLanguageID><mfResortProfileID>` + id + `</mfResortProfileID></Profile>`
}

// reservationXML is a valid two-night booking for guest 500. Its payment instruction points
// to the card ending 2222, which has no token; the card ending 1111 is listed but not used
// for payment, so it is never posted. rateExtra goes into the Rate.
func reservationXML(rateExtra, roomType string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><Reservation xmlns="reservation.fidelio.5.0">
  <reservationID>100</reservationID>
  <ResCreditCards>
    <ResCreditCard><CreditCard xmlns="profile.fidelio.5.0"><creditCardNumber>XXXXXXXXXXXX1111</creditCardNumber><creditCardExpire>2027-08-31</creditCardExpire></CreditCard><resCreditCardRPH>0</resCreditCardRPH></ResCreditCard>
    <ResCreditCard><CreditCard xmlns="profile.fidelio.5.0"><creditCardNumber>XXXXXXXXXXXX2222</creditCardNumber><creditCardExpire>2027-08-31</creditCardExpire></CreditCard><resCreditCardRPH>1</resCreditCardRPH></ResCreditCard>
  </ResCreditCards>
  <SpecialRequests>
    <SpecialRequest mfSpecialRequestType="SPE"><requestCode>EXB</requestCode></SpecialRequest>
  </SpecialRequests>
  <RoomStays><RoomStay reservationStatusType="RESERVED">
    <TimeSpan><startTime>2026-06-30T00:00:00.000</startTime><numberOfTimeUnits>2</numberOfTimeUnits></TimeSpan>
    <RatePlans><RatePlan><Rates><Rate>
      <Amount currencyCode="MYR"><valueNum>382.5</valueNum></Amount>
      <TimeSpan><startTime>2026-06-30T00:00:00.000</startTime><numberOfTimeUnits>2</numberOfTimeUnits></TimeSpan>
      <mfAdults>2</mfAdults>` + rateExtra + `<rateRoomType>SUAT</rateRoomType>
    </Rate></Rates><ratePlanCode>O15A4</ratePlanCode></RatePlan></RatePlans>
    <GuaranteeInfo><mfGuaranteeType>DPPD</mfGuaranteeType></GuaranteeInfo>
    <PaymentInstructions>
      <PaymentInstruction><mfPaymentMethod>MC</mfPaymentMethod><resCreditCardRPH>1</resCreditCardRPH></PaymentInstruction>
    </PaymentInstructions>
    <marketSegmentCode>OAPR</marketSegmentCode><mfchannelCode>SM</mfchannelCode><mfsourceCode>OTA</mfsourceCode>
    <roomInventoryCode>` + roomType + `</roomInventoryCode>
  </RoomStay></RoomStays>
  <ResGuests><ResGuest><arrivalTime>2026-06-30T00:00:00.000</arrivalTime><departureTime>2026-07-02T00:00:00.000</departureTime></ResGuest></ResGuests>
  <ResProfiles>
    <ResProfile><Profile xmlns="profile.fidelio.5.0" profileType="GUEST"><IndividualName><nameSur>Embedded</nameSur></IndividualName><primaryLanguageID>QQ</primaryLanguageID><mfResortProfileID>500</mfResortProfileID></Profile></ResProfile>
    <ResProfile><Profile xmlns="profile.fidelio.5.0" profileType="GUEST"><IndividualName><nameSur>Exported</nameSur></IndividualName><primaryLanguageID>QQ</primaryLanguageID><mfResortProfileID>1</mfResortProfileID></Profile></ResProfile>
  </ResProfiles>
</Reservation>`
}

// find returns the issues matching srcID and field (field may be a prefix ending in "*").
func find(is []Issue, srcID, field string) []Issue {
	var out []Issue
	for _, i := range is {
		match := i.Field == field
		if p, ok := strings.CutSuffix(field, "*"); ok {
			match = strings.HasPrefix(i.Field, p)
		}
		if i.SrcID == srcID && match {
			out = append(out, i)
		}
	}
	return out
}

// TestOffline covers every check of the phase 7a acceptance in one folder.
func TestOffline(t *testing.T) {
	dir := t.TempDir()
	name30 := strings.Repeat("a", 30)
	// Two messages of profile 1: the newest (label 2) is validated, 1b is superseded (phase 59a).
	writeFile(t, filepath.Join(dir, "profile", "1.xml"), withLabel(guestXML("1",
		`<IndividualName><nameSur>`+name30+`</nameSur><nameFirst>.</nameFirst><nameNick>x</nameNick></IndividualName>`), "PROFILE", "2"))
	writeFile(t, filepath.Join(dir, "profile", "1b.xml"), withLabel(guestXML("1", `<IndividualName><nameSur>B</nameSur></IndividualName>`), "PROFILE", "1"))
	writeFile(t, filepath.Join(dir, "profile", "2.xml"), guestXML("2", `<IndividualName><nameSur>`+strings.Repeat("b", 41)+`</nameSur></IndividualName>
		<ElectronicAddresses><ElectronicAddress electronicAddressType="EMAIL"><eAddress>no-at-sign</eAddress></ElectronicAddress></ElectronicAddresses>`))
	writeFile(t, filepath.Join(dir, "profile", "broken.xml"), `<Profile xmlns="profile.fidelio.5.0"><oops>`)
	writeFile(t, filepath.Join(dir, "reservation", "100.xml"), reservationXML(`<mfChildren>1</mfChildren><mfChildren4>1</mfChildren4>`, "ZZZ"))

	var files []string
	for _, sub := range []string{"profile", "reservation"} {
		m, _ := filepath.Glob(filepath.Join(dir, sub, "*.xml"))
		files = append(files, m...)
	}
	is := Offline(files, testOptions(t))

	type want struct {
		name, srcID, field, severity, code string
	}
	for _, w := range []want{
		{"unmapped code", "100", "RoomStay/roomInventoryCode", transform.SeverityError, "ZZZ"},
		{"preference in several groups", "100", "SpecialRequests/SpecialRequest[1]/requestCode", transform.SeverityWarning, "EXB"},
		{"child beyond the buckets", "100", "Rate/mfChildren4", transform.SeverityError, "1"},
		{"card without a token", "100", "ResCreditCard/CreditCard", transform.SeverityWarning, "*2222"},
		{"embedded profile only in the reservation", "500", "primaryLanguageID", transform.SeverityError, "QQ"},
		{"name of exactly 30 characters", "1", "IndividualName/nameSur", transform.SeverityWarning, ""},
		{"name without letters", "1", "IndividualName/nameFirst", transform.SeverityWarning, ""},
		{"unknown element", "1", "IndividualName/nameNick", transform.SeverityWarning, ""},
		{"name over 40", "2", "IndividualName/nameSur", transform.SeverityError, ""},
		{"invalid email", "2", "ElectronicAddresses/ElectronicAddress[1]/eAddress", transform.SeverityWarning, ""},
	} {
		got := find(is, w.srcID, w.field)
		if len(got) != 1 || got[0].Severity != w.severity || got[0].Code != w.code {
			t.Errorf("%s: want one %s on %s/%s with code %q, got %+v", w.name, w.severity, w.srcID, w.field, w.code, got)
		}
	}
	if got := find(is, "100", "ResCreditCard/*"); len(got) != 1 {
		t.Errorf("only the posted card is checked: %+v", got)
	}
	// The export copy of profile 1 wins: the embedded copy's unmapped QQ is not reported.
	if got := find(is, "1", "primaryLanguageID"); len(got) != 0 {
		t.Errorf("embedded copy of an exported profile must not be validated: %+v", got)
	}
	var dup, broken bool
	for _, i := range is {
		dup = dup || (i.SrcID == "1" && strings.HasSuffix(i.File, "profile/1b.xml") && i.Severity == transform.SeverityWarning &&
			strings.HasPrefix(i.Problem, "older message (OXI label 1) of the profile: not posted (Ignore); the newest message is ") && strings.HasSuffix(i.Problem, "profile/1.xml (label 2)"))
		broken = broken || (i.Entity == "file" && strings.HasSuffix(i.File, "broken.xml") && i.Severity == transform.SeverityError)
		if strings.Contains(i.File, `\`) {
			t.Errorf("file paths use forward slashes: %s", i.File)
		}
		if strings.Contains(i.Code, name30) || strings.Contains(i.Code, "no-at-sign") {
			t.Errorf("names and emails never go into code: %+v", i)
		}
	}
	if !dup || !broken {
		t.Errorf("older message of profile 1 reported: %v, broken file reported: %v\n%+v", dup, broken, is)
	}
	if !HasErrors(is) {
		t.Error("HasErrors = false")
	}
	for i := 1; i < len(is); i++ {
		if is[i-1].File > is[i].File {
			t.Fatalf("not sorted by file at %d: %s > %s", i, is[i-1].File, is[i].File)
		}
	}
}

func TestOfflineCleanFolder(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "1.xml"), guestXML("1", `<IndividualName><nameSur>Phua</nameSur><nameFirst>Yvonne</nameFirst></IndividualName>`))
	if is := Offline([]string{filepath.Join(dir, "1.xml")}, testOptions(t)); len(is) != 0 {
		t.Errorf("want no issues, got %+v", is)
	}
}
