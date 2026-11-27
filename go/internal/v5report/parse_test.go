package v5report

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/v5report/v5reporttest"
)

// ln builds a line from x, text pairs.
func ln(page int, y float64, xt ...any) Line {
	l := Line{Page: page, Y: y}
	for i := 0; i < len(xt); i += 2 {
		x := float64(xt[i].(int))
		s := xt[i+1].(string)
		l.Cells = append(l.Cells, Cell{X: x, End: x + float64(len(s))*4, Text: s})
	}
	return l
}

func TestParseAmount(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
		ok   bool
	}{
		{"1,120,854.95", 112085495, true},
		{"- 59,350.00", -5935000, true},
		{"-  1,152,482.04", -115248204, true},
		{"0.00", 0, true},
		{"(5.00)", -500, true},
		{"5.00-", -500, true},
		{"41192", 0, false},
		{"12/08/26", 0, false},
		{"1 of 2", 0, false},
		{"", 0, false},
	} {
		got, ok := ParseAmount(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseAmount(%q) = %d %v, want %d %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if s := FormatCents(-5935000); s != "-59350.00" {
		t.Errorf("FormatCents = %s", s)
	}
}

// TestLines: glyphs on one baseline (within 2 points) make one line, top to bottom; a gap
// starts a new cell; spaces inside a cell stay.
func TestLines(t *testing.T) {
	word := func(x, y float64, s string) []Glyph {
		var gs []Glyph
		for i, r := range s {
			gs = append(gs, Glyph{X: x + float64(i)*4, Y: y, W: 4, S: string(r)})
		}
		return gs
	}
	var gs []Glyph
	gs = append(gs, word(119, 600.4, "9001")...) // drawn as its own column block
	gs = append(gs, word(8, 600, "Guest A")...)
	gs = append(gs, word(8, 700, "Name")...)
	gs = append(gs, word(540, 599.2, "- 10.00")...)
	ls := Lines(1, gs)
	if len(ls) != 2 || len(ls[0].Cells) != 1 || ls[0].Cells[0].Text != "Name" {
		t.Fatalf("lines %+v", ls)
	}
	var texts []string
	for _, c := range ls[1].Cells {
		texts = append(texts, c.Text)
	}
	if strings.Join(texts, "|") != "Guest A|9001|- 10.00" {
		t.Errorf("cells %q", texts)
	}
}

// arLines is a masked AR Detailed Aging over two pages: an account with an unapplied payment (no
// invoice number), an account continued on page 2, the section and accrual totals.
func arLines(accountTotal string) []Line {
	hdr := func(p int) []Line {
		return []Line{
			ln(p, 550, 332, "AR Detailed Aging"),
			ln(p, 524, 7, "Account Name", 116, "Account No."),
			ln(p, 511, 9, "Guest Name", 116, "Invoice No.", 169, "Folio No.", 223, "Post Date", 312, "Up to 30", 736, "Total"),
			ln(p, 493, 7, "A/R Ledger"),
		}
	}
	ls := hdr(1)
	ls = append(ls,
		ln(1, 477, 7, "Tour Operator", 116, "TI267"),
		ln(1, 461, 9, "*AR Payment CL", 223, "01/05/25", 301, "152,271.54", 715, "152,271.54"),
		ln(1, 448, 9, "Guest B", 116, "41101", 196, "131601", 223, "21/05/25", 305, "44,334.40", 719, "44,334.40"),
		ln(1, 433, 185, "Total", 301, "196,605.94", 715, "196,605.94"),
		ln(1, 418, 7, "Total Energies Ltd", 116, "CO001"), // a name starting with "Total" is not a total
		ln(1, 403, 9, "Guest C", 116, "41192", 196, "131602", 223, "12/08/26", 295, "1,000.00", 709, "1,000.00"),
		ln(1, 42, 12, "Filter", 34, "Age Credits N", 375, "Page 1 of 2"),
		ln(1, 25, 34, "Business Date 13/08/26"),
	)
	ls = append(ls, hdr(2)...)
	ls = append(ls,
		ln(2, 477, 7, "Total Energies Ltd", 116, "CO001"),
		ln(2, 461, 9, "Guest D", 115, "41193", 195, "131603", 222, "12/08/26", 309, "500.00", 723, "500.00"),
		ln(2, 433, 185, "Total", 305, accountTotal, 719, accountTotal),
		ln(2, 312, 185, "Total A/R Ledger", 291, "198,105.94", 705, "198,105.94"),
		ln(2, 294, 7, "Accruals"),
		ln(2, 282, 185, "Total Accruals"),
		ln(2, 278, 323, "0.00", 736, "0.00"),
		ln(2, 261, 185, "Grand Total", 291, "198,105.94", 705, "198,105.94"),
	)
	return ls
}

func TestParseAR(t *testing.T) {
	rep, err := Parse(KindAR, arLines("1,500.00"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Account: "TI267", Date: "01/05/25", Cents: 15227154, Page: 1},
		{Account: "TI267", Key: "41101", Date: "21/05/25", Cents: 4433440, Page: 1},
		{Account: "CO001", Key: "41192", Date: "12/08/26", Cents: 100000, Page: 1},
		{Account: "CO001", Key: "41193", Date: "12/08/26", Cents: 50000, Page: 2},
	}
	if fmt.Sprint(rep.Entries) != fmt.Sprint(want) {
		t.Errorf("entries\n%v\nwant\n%v", rep.Entries, want)
	}
	if len(rep.Totals) != 5 || rep.Totals[1].Account != "CO001" || rep.Totals[3].Label != "Total Accruals" {
		t.Errorf("totals %+v", rep.Totals)
	}
	// A total that does not match the lines read refuses the report.
	if _, err := Parse(KindAR, arLines("1,400.00")); err == nil || !strings.Contains(err.Error(), "total of account CO001 is 1400.00, the lines read add up to 1500.00") {
		t.Errorf("mismatch: %v", err)
	}
}

func depositLines(grand string) []Line {
	return []Line{
		ln(1, 754, 256, "Deposit Ledger"),
		ln(1, 723, 8, "Name", 119, "Conf.No.", 240, "Arr.", 527, "Deposit Balance"),
		ln(1, 712, 240, "Date", 279, "Date"),
		ln(1, 693, 8, "Guest A", 119, "8340508", 240, "18/09/26", 318, "V46A", 533, "- 1,892,573.53"),
		ln(1, 681, 8, "Guest B", 119, "9599258", 240, "20/09/26", 545, "- 59,350.00"),
		ln(1, 16, 281, "Page 1 of 2", 506, "deposit_ledger"),
		ln(2, 723, 8, "Name", 120, "Conf. No.", 527, "Deposit Balance"),
		ln(2, 693, 8, "Guest C", 120, "10305258", 533, "- 2,083.29"),
		ln(2, 501, 439, "Grand Total", 524, grand),
		ln(2, 16, 281, "Page 2 of 2", 506, "deposit_ledger"),
	}
}

func TestParseDeposit(t *testing.T) {
	rep, err := Parse(KindDeposit, depositLines("- 1,954,006.82"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Entries) != 3 || rep.Entries[0].Key != "8340508" || rep.Entries[0].Cents != -189257353 || rep.Entries[2].Page != 2 {
		t.Errorf("entries %+v", rep.Entries)
	}
	if _, err := Parse(KindDeposit, depositLines("- 1.00")); err == nil || !strings.Contains(err.Error(), "report not read completely") {
		t.Errorf("mismatch: %v", err)
	}
	// Without its Grand Total the report is only part of one.
	ls := depositLines("0.00")
	if _, err := Parse(KindDeposit, append(ls[:8:8], ls[9])); err == nil || !strings.Contains(err.Error(), "no Grand Total") {
		t.Errorf("no grand total: %v", err)
	}
	if _, err := Parse(KindGuest, depositLines("0.00")); err == nil || !strings.Contains(err.Error(), "not a V5 Guest Ledger report") {
		t.Errorf("wrong report: %v", err)
	}
	bad := depositLines("0.00")
	bad[4] = ln(1, 681, 8, "Guest B", 119, "9599258", 240, "20/09/26")
	if _, err := Parse(KindDeposit, bad); err == nil || !strings.Contains(err.Error(), "confirmation 9599258 has no balance") {
		t.Errorf("no balance: %v", err)
	}
}

func TestParseGuest(t *testing.T) {
	ls := []Line{
		ln(1, 745, 263, "Guest Ledger"),
		ln(1, 714, 24, "Room No.", 87, "Name", 305, "Conf. No.", 542, "Balance"),
		ln(1, 695, 16, "Checked-In"),
		ln(1, 678, 24, "3045", 87, "Guest A", 305, "9873508", 553, "0.00"),
		ln(1, 664, 24, "9007", 87, "Guest B", 305, "10451514", 553, "609.90"),
		ln(1, 27, 14, "Filter", 41, "Reservation Status All", 306, "1 of 2", 451, "guest_ledger"),
		ln(2, 714, 24, "Room No.", 87, "Name", 305, "Conf. No.", 542, "Balance"),
		ln(2, 298, 24, "V33A", 87, "Guest C", 305, "10450008", 533, "-13,509.36"),
		ln(2, 194, 395, "Subtotal", 530, "-12,899.46"),
		ln(2, 179, 382, "Grand Total", 530, "-12,899.46"),
	}
	rep, err := Parse(KindGuest, ls)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Entries) != 3 || rep.Entries[1].Key != "10451514" || rep.Entries[2].Cents != -1350936 || len(rep.Totals) != 2 {
		t.Errorf("report %+v", rep)
	}
}

// TestReadPDF reads a tiny PDF drawn column by column, as V5 draws its reports.
func TestReadPDF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deposit.pdf")
	err := v5reporttest.WritePDF(path, []v5reporttest.Text{
		{X: 256, Y: 754, S: "Deposit Ledger"},
		{X: 8, Y: 723, S: "Name"}, {X: 8, Y: 693, S: "Guest A"}, {X: 8, Y: 681, S: "Guest B"},
		{X: 119, Y: 723, S: "Conf.No."}, {X: 119, Y: 693, S: "8340508"}, {X: 119, Y: 681, S: "9599258"},
		{X: 460, Y: 723, S: "Deposit Balance"}, {X: 460, Y: 693, S: "- 1,892,573.53"}, {X: 460, Y: 681, S: "- 59,350.00"},
		{X: 300, Y: 501, S: "Grand Total"}, {X: 460, Y: 501, S: "- 1,951,923.53"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Load(KindDeposit, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Entries) != 2 || rep.Entries[1].Key != "9599258" || rep.Entries[1].Cents != -5935000 {
		t.Errorf("entries %+v", rep.Entries)
	}
	if _, err := Read(filepath.Join(t.TempDir(), "missing.pdf")); err == nil {
		t.Error("a missing file was read")
	}
	junk := filepath.Join(t.TempDir(), "junk.pdf")
	os.WriteFile(junk, []byte("not a pdf"), 0o644)
	if _, err := Read(junk); err == nil {
		t.Error("a file that is not a PDF was read")
	}
}

// TestParseTextKeys: test data uses letters in its keys (UAT16E1, UATTEST16C); they are read, a key
// with a space is refused, and the footer's "1 of 2" under the key column is still ignored.
func TestParseTextKeys(t *testing.T) {
	ls := []Line{
		ln(1, 745, 263, "Guest Ledger"),
		ln(1, 714, 24, "Room No.", 87, "Name", 305, "Conf. No.", 542, "Balance"),
		ln(1, 678, 24, "0101", 87, "Guest A", 305, "UAT16D", 553, "0.00"),
		ln(1, 664, 24, "0102", 87, "Guest B", 305, "DEMO-7", 553, "25.00"),
		ln(1, 179, 382, "Grand Total", 530, "25.00"),
		ln(1, 27, 14, "Filter", 306, "1 of 1", 451, "guest_ledger"),
	}
	rep, err := Parse(KindGuest, ls)
	if err != nil || len(rep.Entries) != 2 || rep.Entries[0].Key != "UAT16D" || rep.Entries[1].Key != "DEMO-7" {
		t.Fatalf("%+v %v", rep, err)
	}
	ls[3] = ln(1, 664, 24, "0102", 87, "Guest B", 305, "DEMO 7", 553, "25.00")
	if _, err := Parse(KindGuest, ls); err == nil || !strings.Contains(err.Error(), `"DEMO 7" is not a confirmation number`) {
		t.Errorf("key with a space: %v", err)
	}
	ar := arLines("1,500.00")
	ar[9] = ln(1, 403, 9, "Guest C", 116, "UAT16E1", 196, "131602", 223, "12/08/26", 295, "1,000.00", 709, "1,000.00")
	rep, err = Parse(KindAR, ar)
	if err != nil || rep.Entries[2].Key != "UAT16E1" {
		t.Errorf("AR text invoice: %v %+v", err, rep)
	}
}

// glued builds a line from glyphs, one per character 4 points wide, as Read does: each x, text
// pair starts at x, so a name that ends where the next column starts runs into it with no gap.
func glued(page int, y float64, xt ...any) Line {
	var gs []Glyph
	for i := 0; i < len(xt); i += 2 {
		x := float64(xt[i].(int))
		for j, r := range xt[i+1].(string) {
			gs = append(gs, Glyph{X: x + float64(j)*4, Y: y, W: 4, S: string(r)})
		}
	}
	return Lines(page, gs)[0]
}

// TestParseGluedKey: V5 cuts a long name at its column's width and prints the account or
// confirmation number right after it (PDXSIN 25 Nov: "Air New Zealand Ltd (SingapAIRN008",
// "DBS Bank Ltd - Room Rental - 6674047"); the cell is split under the key header.
func TestParseGluedKey(t *testing.T) {
	// AR: the account header of TI267 glued to its 27-character name (8 + 27*4 = 116).
	ar := arLines("1,500.00")
	ar[4] = glued(1, 477, 8, "Tour Operator Company Singa", 116, "TI267")
	if len(ar[4].Cells) != 1 {
		t.Fatalf("not glued: %+v", ar[4].Cells)
	}
	rep, err := Parse(KindAR, ar)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Entries) != 4 || rep.Entries[0].Account != "TI267" || rep.Entries[1].Account != "TI267" {
		t.Errorf("AR entries %+v", rep.Entries)
	}

	// Deposit: the name runs into the confirmation number (11 + 27*4 = 119, under its header).
	dep := depositLines("- 1,954,006.82")
	dep[4] = glued(1, 681, 11, "DBS Bank Ltd - Room Rental ", 119, "9599258", 240, "20/09/26", 545, "- 59,350.00")
	rep, err = Parse(KindDeposit, dep)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Entries) != 3 || rep.Entries[1].Key != "9599258" || rep.Entries[1].Cents != -5935000 {
		t.Errorf("deposit entries %+v", rep.Entries)
	}
	// The last digit of a name glued to the number is the name's, not the key's.
	dep[4] = glued(1, 681, 11, "Winnie Ng, Thursday, 24 De2", 119, "9599258", 240, "20/09/26", 545, "- 59,350.00")
	if rep, err = Parse(KindDeposit, dep); err != nil || rep.Entries[1].Key != "9599258" {
		t.Errorf("name ending in a digit: %+v %v", rep, err)
	}

	// Text with no key under the header is left as read: still refused.
	dep[4] = glued(1, 681, 8, "A name that runs on and on and on", 240, "20/09/26", 545, "- 59,350.00")
	if _, err := Parse(KindDeposit, dep); err == nil || !strings.Contains(err.Error(), "has no confirmation number") {
		t.Errorf("no key: %v", err)
	}
}
