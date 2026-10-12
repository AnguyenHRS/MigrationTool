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
// signed-off create body, without error problems and without empty values, and its routing
// requests (expected/reservation/<id>.routing.json, a list; absent = no routing).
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
			if bytes.Contains(got, []byte("outing")) {
				t.Error("the create body carries routing; OPERA Cloud drops it there")
			}
			wantRouting, err := os.ReadFile(filepath.Join(testdataDir, "expected", "reservation", id+".routing.json"))
			switch {
			case os.IsNotExist(err):
				if len(body.Routing) > 0 {
					t.Errorf("%d routing request(s) but no expected/reservation/%s.routing.json", len(body.Routing), id)
				}
			case err != nil:
				t.Fatal(err)
			default:
				gotRouting := encode(t, body.Routing)
				if !bytes.Equal(gotRouting, bytes.ReplaceAll(wantRouting, []byte("\r\n"), []byte("\n"))) {
					t.Errorf("routing differs from expected/reservation/%s.routing.json\n--- got\n%s", id, gotRouting)
				}
				// comp and request are empty objects by design (the request shape UAT stores);
				// everything that carries data is in the folio.
				for _, rq := range body.Routing {
					assertNoEmptyValues(t, encode(t, rq.Criteria.Folio))
				}
				// Known bug 2: routing by billing instructions only, never transaction codes.
				if bytes.Contains(gotRouting, []byte("transactionCode")) {
					t.Error("routing contains a transactionCode")
				}
			}
		})
	}
}
