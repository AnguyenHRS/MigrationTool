package catalogue

import (
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue/catalogtest"
	"oxi2ohip/internal/mapping"
)

func TestFromMapping(t *testing.T) {
	base, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load("../mapping/testdata/mapping")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := FromMapping(set, base)
	if err != nil {
		t.Fatal(err)
	}

	// Bound lists hold exactly the keys of their mapping files.
	if got, want := cat.Len(ListRooms), len(set.File("RoomsMapping").Collection); got != want || cat.Source(ListRooms) != SourceMapping {
		t.Errorf("rooms: %d codes from %s, want %d from mapping", got, cat.Source(ListRooms), want)
	}
	if cat.Has(ListRooms, "101") && !keyOf(set, "RoomsMapping", "101") {
		t.Error("rooms must not keep the base cloud's codes")
	}
	// guaranteeCodes is shared by two files: the union of their keys.
	for _, code := range []string{"DCCG", "HOLD", "TBLK", "DBLK", "TALL"} {
		if !cat.Has(ListGuaranteeCodes, code) {
			t.Errorf("guaranteeCodes lacks %s", code)
		}
	}
	if !cat.Has(ListPreferenceGroups, "SMOKING") || cat.Source(ListPreferenceGroups) != SourceMapping {
		t.Error("preference groups not taken from the group mapping files")
	}
	// Lists no file is bound to come from the base snapshot, marked as cloud.
	if !cat.Has(ListReservationStatuses, "RESERVED") || cat.Source(ListReservationStatuses) != SourceCloud {
		t.Error("reservationStatuses not copied from the base")
	}
	if !cat.Has(ListPaymentTypes, "CASH") {
		t.Error("paymentTypes not copied from the base")
	}

	// By construction no bound cloud code is missing.
	problems, _ := CheckMapping(set, cat, false)
	for _, p := range problems {
		if strings.Contains(p.Problem, "not in the cloud list") {
			t.Errorf("unexpected: %+v", p)
		}
	}
}

func TestFromMappingNeedsEveryBoundFile(t *testing.T) {
	base, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load("../mapping/testdata/mapping")
	if err != nil {
		t.Fatal(err)
	}
	delete(set.Files, "RoomsMapping")
	if _, err := FromMapping(set, base); err == nil || !strings.Contains(err.Error(), "RoomsMapping.json") {
		t.Errorf("err = %v", err)
	}
}

func keyOf(set *mapping.Set, file, code string) bool {
	_, ok := set.File(file).Collection[code]
	return ok
}
