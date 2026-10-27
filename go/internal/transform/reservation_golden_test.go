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

// reservationCatalogueDir holds the test-only OGP package codes (see its README.md).
const reservationCatalogueDir = "testdata/reservation-catalogue"

// goldenReservationOptions: the settings the expected files were curated with (defaults,
// hotel AJM in Bangkok time, no token file, no job store), codes resolved against the shared
// catalogue plus reservationCatalogueDir.
func goldenReservationOptions(t *testing.T) ReservationOptions {
	t.Helper()
	p := goldenOptions(t)
	s := config.DefaultSettings()
	return ReservationOptions{
		Resolver:           goldenResolver(t, reservationCatalogueDir),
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
// samples/reservation-ogp holds OGP reservations beyond the legacy set (phase 17: stand-alone
// packages, fixed charges), kept apart from the legacy samples the CLI and orchestrator tests count.
func TestReservationGolden(t *testing.T) {
	opt := goldenReservationOptions(t)
	for _, folder := range []string{"reservation", "reservation-ogp"} {
		goldenReservationFolder(t, folder, opt)
	}
}

func goldenReservationFolder(t *testing.T, folder string, opt ReservationOptions) {
	samples, err := filepath.Glob(filepath.Join(testdataDir, "samples", folder, "*.xml"))
	if err != nil || len(samples) == 0 {
		t.Fatalf("no samples in %s (%v)", folder, err)
	}
	for _, path := range samples {
		id := strings.TrimSuffix(filepath.Base(path), ".xml")
		t.Run(folder+"/"+id, func(t *testing.T) {
			body, ps := transformReservationFile(t, path, opt)
			if HasErrors(ps) {
				t.Errorf("problems: %+v", ps)
			}
			got := encode(t, body)
			want, err := os.ReadFile(filepath.Join(testdataDir, "expected", folder, id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
			if !bytes.Equal(got, want) {
				t.Errorf("output differs from expected/%s/%s.json\n--- got\n%s", folder, id, got)
			}
			assertNoEmptyValues(t, got)
			if bytes.Contains(got, []byte("outing")) {
				t.Error("the create body carries routing; OPERA Cloud drops it there")
			}
			wantRouting, err := os.ReadFile(filepath.Join(testdataDir, "expected", folder, id+".routing.json"))
			switch {
			case os.IsNotExist(err):
				if len(body.Routing) > 0 {
					t.Errorf("%d routing request(s) but no expected/%s/%s.routing.json", len(body.Routing), folder, id)
				}
			case err != nil:
				t.Fatal(err)
			default:
				gotRouting := encode(t, body.Routing)
				if !bytes.Equal(gotRouting, bytes.ReplaceAll(wantRouting, []byte("\r\n"), []byte("\n"))) {
					t.Errorf("routing differs from expected/%s/%s.routing.json\n--- got\n%s", folder, id, gotRouting)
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
			// Fixed charges (phase 17c): expected/<folder>/<id>.fixedcharges.json, a list of
			// postFixedCharges bodies; absent = none.
			wantFixed, err := os.ReadFile(filepath.Join(testdataDir, "expected", folder, id+".fixedcharges.json"))
			switch {
			case os.IsNotExist(err):
				if len(body.FixedCharges) > 0 {
					t.Errorf("%d fixed charge(s) but no expected/%s/%s.fixedcharges.json", len(body.FixedCharges), folder, id)
				}
			case err != nil:
				t.Fatal(err)
			default:
				gotFixed := encode(t, body.FixedCharges)
				if !bytes.Equal(gotFixed, bytes.ReplaceAll(wantFixed, []byte("\r\n"), []byte("\n"))) {
					t.Errorf("fixed charges differ from expected/%s/%s.fixedcharges.json\n--- got\n%s", folder, id, gotFixed)
				}
				assertNoEmptyValues(t, gotFixed)
			}
		})
	}
}
