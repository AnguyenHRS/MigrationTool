package transform

import (
	"encoding/json"
	"fmt"
	"testing"
)

// TestAssignRoomBody (phase 46a): the plain and override bodies are as proven on UAT; the force
// body is the user's request (docs/ohip-templates/postRoomAssignment-force.jsonc); force with past
// adds the room-rotation override.
func TestAssignRoomBody(t *testing.T) {
	force := `{"criteria":{"hotelId":"H","reservationIdList":[{"id":"C1","type":"Reservation"}],"roomId":"101",` +
		`"overrideInstructions":{"dirtyRoom":true,"outOfServiceRoom":true,"sleepDiscrepantRoom":true,"occupancyRestriction":true,` +
		`"rateRestriction":true,"inventoryRestriction":true,"roomNumberLocked":true,"holdRoom":true%s},` +
		`"updateRoomTypeCharged":false,"includeDepartureRooms":true,"roomNumberLocked":false}}`
	for _, c := range []struct {
		name        string
		past, force bool
		want        string
	}{
		{"plain", false, false, `{"criteria":{"hotelId":"H","roomId":"101"}}`},
		{"override", true, false, `{"criteria":{"hotelId":"H","roomId":"101","overrideInstructions":{"sleepDiscrepantRoom":true,"overrideRotationRoom":true}}}`},
		{"force", false, true, fmt.Sprintf(force, "")},
		{"force past", true, true, fmt.Sprintf(force, `,"overrideRotationRoom":true`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, err := json.Marshal(AssignRoomBody("H", "C1", "101", c.past, c.force))
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != c.want {
				t.Errorf("body\n got %s\nwant %s", b, c.want)
			}
		})
	}
}
