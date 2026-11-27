package ui

import "testing"

// TestInHouseCSV: the header starts with CONFIRMATION_NO (the Reservation utilities' column), the
// rows keep their order and an issue with a comma is quoted.
func TestInHouseCSV(t *testing.T) {
	got, err := inHouseCSV([]InHouseCSVRow{
		{V5Confirmation: "7810001", OCConfirmation: "949029", State: "Check-in open", OCStatus: "Reserved", Issue: "not checked in: the job store has no check-in for it"},
		{V5ID: "5790073", State: "Extra", Issue: "occupied by A, B"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "CONFIRMATION_NO,V5_RESV_NAME_ID,OC_CONFIRMATION_NO,STATE,OC_STATUS,ISSUE\n" +
		"7810001,,949029,Check-in open,Reserved,not checked in: the job store has no check-in for it\n" +
		",5790073,,Extra,,\"occupied by A, B\"\n"
	if string(got) != want {
		t.Errorf("csv =\n%s\nwant\n%s", got, want)
	}
}
