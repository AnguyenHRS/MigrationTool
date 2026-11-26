package v5extract

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReadExtractXLSXAndCSV(t *testing.T) {
	x, err := Load("testdata/futures.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load("testdata/futures.csv")
	if err != nil {
		t.Fatal(err)
	}
	if len(x) != 12 || len(c) != 12 {
		t.Fatalf("rows: xlsx %d, csv %d, want 12", len(x), len(c))
	}
	for i := range x {
		a, b := x[i], c[i]
		a.Line, b.Line = 0, 0 // the xlsx header is on row 1 of its sheet as well, but keep the check on data
		if a != b {
			t.Errorf("row %d: xlsx %+v, csv %+v", i, a, b)
		}
	}
	want := Reservation{Line: 13, Resort: "HRSSG", ID: "7900012", Confirmation: "8900012", Status: "RESERVED",
		Arrival: "2024-11-06", Departure: "2024-11-08", RateCode: "BAR", RoomType: "BSX", BookedRoomType: "SK", Adults: "1", Children: "0"}
	if x[11] != want {
		t.Errorf("last xlsx row %+v, want %+v", x[11], want)
	}
	if x[10].BlockCode != "BLKA" || x[9].Status != "CANCELLED" || x[5].Status != "PROSPECT" {
		t.Errorf("block, status: %+v %+v %+v", x[10], x[9], x[5])
	}
}

// The guest columns are never read: nothing of them reaches a Reservation.
func TestExtractSkipsGuestColumns(t *testing.T) {
	for _, f := range []string{"testdata/futures.xlsx", "testdata/futures.csv"} {
		rows, err := Load(f)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rows)
		for _, s := range []string{"GUEST", "FIRST", "COMPANY", "AGENT", "GROUP", "CASH", "VISA", "IFERROR"} {
			if strings.Contains(string(b), s) {
				t.Errorf("%s: %q reached the rows", f, s)
			}
		}
	}
}

func TestExtractRefused(t *testing.T) {
	cases := []struct{ name, csv, want string }{
		{"missing column", "RESV_NAME_ID,ARRIVAL\n1,01/01/25\n", "missing column(s) CONFIRMATION_NO"},
		{"bad date", head + "1,2,RESERVED,32/13/24,01/01/25,BAR,,SK,SK\n", "ARRIVAL"},
		{"twice", head + "1,2,RESERVED,01/01/25,02/01/25,BAR,,SK,SK\n1,3,RESERVED,01/01/25,02/01/25,BAR,,SK,SK\n", "lines 2 and 3"},
		{"empty", head, "no reservation lines"},
	}
	for _, c := range cases {
		_, err := ReadCSV(strings.NewReader(c.csv))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := Load("testdata/futures.txt"); err == nil {
		t.Error("a .txt extract was read")
	}
}

const head = "RESV_NAME_ID,CONFIRMATION_NO,RESV_STATUS,ARRIVAL,DEPARTURE,RATE_CODE,BLOCK_CODE,ROOM_CATEGORY_LABEL,BOOKED_ROOM_CATEGORY_LABEL\n"

func TestDate(t *testing.T) {
	for in, want := range map[string]string{"2024-09-26": "2024-09-26", "26/09/24": "2024-09-26", "26-SEP-24": "2024-09-26",
		"26-Sep-2024": "2024-09-26", "2024-09-26 00:00:00": "2024-09-26", "6/9/2024": "2024-09-06"} {
		if got, err := Date(in, false); err != nil || got != want {
			t.Errorf("Date(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got, err := Date("45561", true); err != nil || got != "2024-09-26" {
		t.Errorf("serial: %q %v", got, err)
	}
}

// The in-house extract (phase 37j, RESERVATION_GENERAL_VIEW WHERE RESV_STATUS='CHECKED IN'):
// its share and count columns are read; the guest, company, agent, group, payment and amount
// columns are not.
func TestReadInHouseCSV(t *testing.T) {
	in := "RESORT,RESV_NAME_ID,CONFIRMATION_NO,COMPUTED_RESV_STATUS,RESV_STATUS,ARRIVAL,DEPARTURE,PAYMENT_METHOD,GUEST_NAME,GUEST_FIRST_NAME," +
		"ADULTS,CHILDREN,SHARE_AMOUNT,COMPANY_NAME,TRAVEL_AGENT_NAME,GROUP_NAME,RATE_CODE,BLOCK_CODE,ROOM_CATEGORY_LABEL,BOOKED_ROOM_CATEGORY_LABEL,ROOM,SHARE_ID,SHARE_YN\n" +
		"HRSSG,7413747,8413747,CHECKED IN,CHECKED IN,20-NOV-26,28-NOV-26,VISA,SURNAMEX,FIRSTX,2,1,99.5,COMPANYX,AGENTX,GROUPX,BAR,,SK,SK,0121,555.0,y\n"
	rows, err := ReadCSV(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := Reservation{Line: 2, Resort: "HRSSG", ID: "7413747", Confirmation: "8413747", Status: "CHECKED IN", Arrival: "2026-11-20",
		Departure: "2026-11-28", RateCode: "BAR", RoomType: "SK", BookedRoomType: "SK", Room: "0121", ShareID: "555", ShareYN: "Y",
		Adults: "2", Children: "1"}
	if len(rows) != 1 || rows[0] != want {
		t.Fatalf("rows %+v, want %+v", rows, want)
	}
	// Some exports name the share flag SHARED_YN.
	alt, err := ReadCSV(strings.NewReader(strings.Replace(in, "SHARE_YN", "SHARED_YN", 1)))
	if err != nil || len(alt) != 1 || alt[0].ShareYN != "Y" {
		t.Errorf("SHARED_YN: %+v %v", alt, err)
	}
	b, _ := json.Marshal(rows)
	for _, s := range []string{"SURNAMEX", "FIRSTX", "COMPANYX", "AGENTX", "GROUPX", "VISA", "99.5"} {
		if strings.Contains(string(b), s) {
			t.Errorf("%q reached the rows", s)
		}
	}
}
