package orchestrator

import "testing"

// TestCloudPackageCodeNights (phase 38e): the read-back keeps the custom schedule OPERA holds.
func TestCloudPackageCodeNights(t *testing.T) {
	for name, raw := range map[string]string{
		"stay":  `{"header":{"postingAttributes":{"postingRhythm":{"type":"CustomStaySchedule","customStaySchedule":{"night7":true,"night1":false}}}}}`,
		"night": `{"header":{"postingAttributes":{"postingRhythm":{"type":"CustomNightSchedule","customNightSchedule":{"night7":true}}}}}`,
	} {
		got, err := cloudPackageCode([]byte(raw))
		if err != nil || !got.Nights["night7"] || got.Nights["night1"] {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	got, err := cloudPackageCode([]byte(`{"header":{"postingAttributes":{"postingRhythm":{"type":"LastNight"}}}}`))
	if err != nil || got.Rhythm != "LastNight" || got.Nights != nil {
		t.Errorf("last night: %+v %v", got, err)
	}
}
