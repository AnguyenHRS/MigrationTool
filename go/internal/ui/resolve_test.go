package ui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/store"
)

// resolveDay is the system date of these tests; its day code is 2026 + 33 + 28.
var resolveDay = time.Date(2026, 11, 14, 9, 0, 0, 0, time.Local)

func withResolveDay(t *testing.T) string {
	t.Helper()
	old := today
	today = func() time.Time { return resolveDay }
	t.Cleanup(func() { today = old })
	return strconv.Itoa(config.DayCode(resolveDay))
}

// TestResolveUnlock: the right day code opens Manual resolved; a wrong one is refused without
// showing the right one.
func TestResolveUnlock(t *testing.T) {
	a, _, _ := testApp(t)
	right := withResolveDay(t)
	if err := a.ResolveUnlock(" " + right + " "); err != nil {
		t.Errorf("right code: %v", err)
	}
	for _, code := range []string{"", "1", "2026-11-14"} {
		if err := a.ResolveUnlock(code); err == nil || strings.Contains(err.Error(), right) {
			t.Errorf("code %q: %v", code, err)
		}
	}
}

// TestResolveApplyNeedsHotelCode: Apply runs `resolve apply` only with the hotel code and the
// day code; reservations take the extract of Reservation tracking and need one.
func TestResolveApplyNeedsHotelCode(t *testing.T) {
	a, f, root := testApp(t)
	a.hotel = &Hotel{HotelID: "HRSSG"}
	right := withResolveDay(t)
	csv := filepath.Join(root, "blocks.csv")
	if _, err := a.ResolveApply("block", csv, right, "OTHER"); err == nil || !strings.Contains(err.Error(), "HRSSG") {
		t.Errorf("wrong hotel code: %v", err)
	}
	if _, err := a.ResolveApply("block", csv, "1", "hrssg"); err == nil || strings.Contains(err.Error(), right) {
		t.Errorf("wrong day code: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("a refused apply ran %v", f.calls)
	}
	if _, err := a.ResolveApply("block", csv, right, "hrssg"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls[0], " "); !strings.HasSuffix(got, "resolve apply --code "+right+" block "+csv) {
		t.Errorf("apply args %s", got)
	}
	if _, err := a.ResolveCheck("reservation", csv); err == nil || !strings.Contains(err.Error(), "Reservation tracking") {
		t.Errorf("reservation without the extract: %v", err)
	}
	extract := filepath.Join(root, "Future_Reservation.csv")
	if err := a.SetTrackingFiles(extract, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResolveCheck("reservation", csv); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[len(f.calls)-1]; !slices.Equal(got[len(got)-5:], []string{"resolve", "check", "reservation", csv, extract}) {
		t.Errorf("check args %v", got)
	}
}

// TestResolveTemplateValues: the values a screen lists become the V5 column (once each, the cloud
// column empty); without values the store's open records come from `resolve template`.
func TestResolveTemplateValues(t *testing.T) {
	a, f, root := testApp(t)
	path := filepath.Join(root, "ar.csv")
	n, err := a.ResolveTemplate("ar", path, []string{"CO1", " CO2", "CO1", ""})
	if err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	if got := readText(t, path); got != "V5_AR_NUMBER,CLOUD_AR_NUMBER\nCO1,\nCO2,\n" {
		t.Errorf("template %q", got)
	}
	a.run = func(_ context.Context, args []string, stdout, _ io.Writer) int {
		f.calls = append(f.calls, args)
		io.WriteString(stdout, "V5_BLOCK_CODE,CLOUD_BLOCK_CODE\nGRP1,\n")
		return 0
	}
	n, err = a.ResolveTemplate("block", path, nil)
	if err != nil || n != 1 || readText(t, path) != "V5_BLOCK_CODE,CLOUD_BLOCK_CODE\nGRP1,\n" {
		t.Errorf("from the store: %d %v %q", n, err, readText(t, path))
	}
	if got := f.calls[len(f.calls)-1]; !slices.Equal(got[len(got)-3:], []string{"resolve", "template", "block"}) {
		t.Errorf("template args %v", got)
	}
	if _, err := a.ResolveTemplate("profile", path, nil); err == nil {
		t.Error("kind profile accepted")
	}
}

// TestResolvedByHand: the keys of the records the store holds as resolved by hand, for the
// Pending list; none without a store.
func TestResolvedByHand(t *testing.T) {
	a, _, _ := testApp(t)
	if keys, err := a.ResolvedByHand(); err != nil || len(keys) != 0 {
		t.Fatalf("no store: %v %v", keys, err)
	}
	st, err := store.Open(a.abs(a.paths.Store))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	err = st.ResolveManual(ctx, []store.Manual{
		{Entity: store.EntityReservation, SrcID: "5001", DstID: "R1"},
		{Entity: store.EntityBlock, SrcID: "GRP1", DstID: "B1", Steps: []store.ManualStep{{Step: store.StepBlockGrid, Insert: true}}},
		{Entity: store.EntityARAccount, SrcID: "CO1", DstID: "A1", Confirmation: "HAND1"},
	})
	if err == nil {
		_, err = st.Enqueue(ctx, store.EntityReservation, "5002", store.StepCreate, "b.xml", "h") // not by hand
	}
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	keys, err := a.ResolvedByHand()
	slices.Sort(keys)
	if err != nil || strings.Join(keys, ",") != "ar|CO1,block|GRP1,reservation|5001" {
		t.Errorf("keys %v %v", keys, err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
