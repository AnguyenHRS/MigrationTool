package transform

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestResTALocatorAddBody: the user's body (phase 57b): hotelId and reservationIdList only, the
// reservation's own ID first, the locator as TaRecordLocator.
func TestResTALocatorAddBody(t *testing.T) {
	raw, err := json.Marshal(NewResTALocatorAddBody("HRSSG", "1039180", "TEST/1039180"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"reservations":[{"hotelId":"HRSSG","reservationIdList":[{"id":"1039180","type":"Reservation"},{"id":"TEST/1039180","type":"TaRecordLocator"}]}]}`
	if string(raw) != want {
		t.Errorf("body\n got %s\nwant %s", raw, want)
	}
}

// TestParseCloudResPartsTALocators: the TaRecordLocator IDs of reservationIdList (type case
// aside, empty IDs left out); none when the reservation holds none.
func TestParseCloudResPartsTALocators(t *testing.T) {
	p, err := ParseCloudResParts(json.RawMessage(`{"reservationIdList":[{"id":"1039180","type":"Reservation"},
		{"id":"26964426","type":"Confirmation"},{"id":" TEST/1039180 ","type":"TaRecordLocator"},{"id":"X2","type":"tarecordlocator"},{"id":"","type":"TaRecordLocator"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"TEST/1039180", "X2"}; !reflect.DeepEqual(p.TALocators, want) {
		t.Errorf("TALocators = %q, want %q", p.TALocators, want)
	}
	p, err = ParseCloudResParts(json.RawMessage(`{"reservationIdList":[{"id":"1","type":"Reservation"}]}`))
	if err != nil || len(p.TALocators) != 0 {
		t.Errorf("none expected: %v %q", err, p.TALocators)
	}
}
