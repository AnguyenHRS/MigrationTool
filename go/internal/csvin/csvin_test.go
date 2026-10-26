package csvin

import (
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	// Unquoted header, a quoted value with a comma (as in the AR ledger), a BOM, a blank line,
	// an extra column and the columns in another order than required.
	in := "\xef\xbb\xbfACCOUNT_NO,ACCOUNT_NAME,EXTRA,OPEN\nCO001,AR Others,x, 10 \n\nVO1,\"Villa#33,Someone\",y,5\n"
	rows, err := Read(strings.NewReader(in), []string{"OPEN", "ACCOUNT_NO", "ACCOUNT_NAME"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("%d rows", len(rows))
	}
	if rows[0].Get("ACCOUNT_NO") != "CO001" || rows[0].Get("OPEN") != "10" || rows[0].Line != 2 {
		t.Errorf("row 1 %+v", rows[0])
	}
	if rows[1].Get("ACCOUNT_NAME") != "Villa#33,Someone" || rows[1].Line != 4 {
		t.Errorf("row 2: %q line %d", rows[1].Get("ACCOUNT_NAME"), rows[1].Line)
	}
	if rows[1].Get("NONE") != "" {
		t.Error("unknown column")
	}
}

func TestReadErrors(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty", "", "empty file"},
		{"missing column", "ROOM\n0101\n", `column "ROOM_STATUS" missing`},
		{"duplicate column", "ROOM,ROOM,ROOM_STATUS\n", `column "ROOM" twice`},
		{"field count", "ROOM,ROOM_STATUS\n0101\n", "line 2: 1 fields, header has 2"},
		{"bad quote", "ROOM,ROOM_STATUS\n\"0101,DI\n", "line 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Read(strings.NewReader(tc.in), []string{"ROOM", "ROOM_STATUS"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err %v, want %q", err, tc.want)
			}
		})
	}
}
