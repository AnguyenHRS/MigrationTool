package transform

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/oxi"
)

// goldenReservationOptions: the settings the expected files were curated with (defaults,
// hotel AJM in Bangkok time, no token file, no job store).
func goldenReservationOptions(t *testing.T) ReservationOptions {
	t.Helper()
	p := goldenOptions(t)
	s := config.DefaultSettings()
	return ReservationOptions{
		Resolver:           p.Resolver,
		HotelID:            "AJM",
		Location:           p.Location,
		BucketAges:         s.BucketAges(),
		PseudoRoomTypes:    s.PseudoRoomTypes,
		SkipSystemComments: s.SkipSystemComments,
	}
}

func transformReservationFile(t *testing.T, path string, opt ReservationOptions) (*ReservationBody, []Problem) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := oxi.ParseReservation(f)
	if err != nil {
		t.Fatal(err)
	}
	return Reservation(r, opt)
}

// TestReservationGolden: acceptance check of phase 5a. Every sample gives exactly its
// signed-off create body, without error problems and without empty values.
func TestReservationGolden(t *testing.T) {
	opt := goldenReservationOptions(t)
	samples, err := filepath.Glob(filepath.Join(testdataDir, "samples", "reservation", "*.xml"))
	if err != nil || len(samples) == 0 {
		t.Fatalf("no reservation samples (%v)", err)
	}
	for _, path := range samples {
		id := strings.TrimSuffix(filepath.Base(path), ".xml")
		t.Run(id, func(t *testing.T) {
			body, ps := transformReservationFile(t, path, opt)
			if HasErrors(ps) {
				t.Errorf("problems: %+v", ps)
			}
			got := encode(t, body)
			want, err := os.ReadFile(filepath.Join(testdataDir, "expected", "reservation", id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
			if !bytes.Equal(got, want) {
				t.Errorf("output differs from expected/reservation/%s.json\n--- got\n%s", id, got)
			}
			assertNoEmptyValues(t, got)
			// Known bug 2: routing by billing instructions only, never transaction codes.
			if bytes.Contains(got, []byte("transactionCode")) {
				t.Error("body contains a transactionCode")
			}
		})
	}
}
