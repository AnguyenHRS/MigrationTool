package transform

import (
	"encoding/json"
	"testing"
)

// TestKeepCloudStay (phase 58c): the first PUT of a guest leaving a share keeps the cloud's room
// type, room type charged and block on every night (a night the cloud lacks takes its first
// night's); dropBlock leaves the block out.
func TestKeepCloudStay(t *testing.T) {
	raw := json.RawMessage(`{"roomStay":{"roomRates":[
		{"start":"2027-06-14","end":"2027-06-14","roomType":"DXKB","roomTypeCharged":"DXKB","reservationBlock":{"blockIdList":[{"id":"167680","type":"Block"}]}},
		{"start":"2027-06-15","end":"2027-06-15","roomType":"DXKB","roomTypeCharged":"DXKB","reservationBlock":{"blockIdList":[{"id":"167680","type":"Block"}]}}]}}`)
	cloud, err := ParseCloudReservation(raw)
	if err != nil {
		t.Fatal(err)
	}
	if cloud.Blocks["2027-06-14"] != "167680" || cloud.Blocks["2027-06-15"] != "167680" {
		t.Fatalf("blocks %v", cloud.Blocks)
	}
	put := func() PutReservationBody {
		return PutReservationBody{Reservations: []map[string]any{{"roomStay": map[string]any{"roomRates": []any{
			map[string]any{"start": "2027-06-14", "roomType": "S1KB", "roomTypeCharged": "S1KB", "ratePlanCode": "RACK",
				"reservationBlock": map[string]any{"blockIdList": []any{map[string]any{"id": "167681", "type": "Block"}}}},
			map[string]any{"start": "2027-06-16", "roomType": "S1KB", "ratePlanCode": "RACK"},
		}}}}}
	}
	for _, drop := range []bool{false, true} {
		p := put()
		KeepCloudStay(p, cloud, drop)
		for _, x := range p.Reservations[0]["roomStay"].(map[string]any)["roomRates"].([]any) {
			rr := x.(map[string]any)
			b, _ := json.Marshal(rr["reservationBlock"])
			if rr["roomType"] != "DXKB" || rr["roomTypeCharged"] != "DXKB" || rr["ratePlanCode"] != "RACK" {
				t.Errorf("drop %v: night %v: %v", drop, rr["start"], rr)
			}
			want := `{"blockIdList":[{"id":"167680","type":"Block"}]}`
			if drop {
				want = "null"
			}
			if string(b) != want {
				t.Errorf("drop %v: night %v block %s, want %s", drop, rr["start"], b, want)
			}
		}
	}
	if got := RoomStayBlock(json.RawMessage(`{"roomRates":[{"start":"2027-06-14"},{"start":"2027-06-15","reservationBlock":{"blockIdList":[{"id":"9","type":"Block"}]}}]}`)); got != "9" {
		t.Errorf("RoomStayBlock %q", got)
	}
	if got := RoomStayBlock(json.RawMessage(`{"roomRates":[{"start":"2027-06-14"}]}`)); got != "" {
		t.Errorf("RoomStayBlock without a block %q", got)
	}
}
