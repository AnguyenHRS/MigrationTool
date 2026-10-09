package oxi

import (
	"slices"
	"testing"
)

func TestUnknownElements(t *testing.T) {
	tests := []struct {
		name string
		xml  string
		want []string
	}{
		{"all known", `<Profile xmlns="profile.fidelio.5.0" profileType="GUEST"><IndividualName><nameSur>A</nameSur></IndividualName></Profile>`, nil},
		{"unknown element with text", `<Profile xmlns="profile.fidelio.5.0"><IndividualName><nameSur>A</nameSur><nameNick>B</nameNick></IndividualName></Profile>`,
			[]string{"IndividualName/nameNick"}},
		{"unknown attribute", `<Profile xmlns="profile.fidelio.5.0" colour="red"><PhoneNumbers><PhoneNumber flag="x"/></PhoneNumbers></Profile>`,
			[]string{"@colour", "PhoneNumbers/PhoneNumber/@flag"}},
		{"empty unknown element is not data", `<Profile xmlns="profile.fidelio.5.0"><SalesExtention/><Extra>  </Extra></Profile>`, nil},
		{"unknown element with data deeper down", `<Profile xmlns="profile.fidelio.5.0"><Extra><Inner a="1"/></Extra></Profile>`, []string{"Extra"}},
		{"embedded profile in a reservation, reported once", `<Reservation xmlns="reservation.fidelio.5.0"><ResProfiles>
			<ResProfile><Profile><mystery>1</mystery></Profile></ResProfile>
			<ResProfile><Profile><mystery>2</mystery></Profile></ResProfile></ResProfiles></Reservation>`,
			[]string{"ResProfiles/ResProfile/Profile/mystery"}},
		{"intermediate wrapper of a > tag is known", `<Reservation xmlns="reservation.fidelio.5.0"><RoomStays><RoomStay><RatePlans><RatePlan/></RatePlans></RoomStay></RoomStays></Reservation>`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := parseBytes([]byte(tt.xml))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(f.Unknown, tt.want) && !(len(f.Unknown) == 0 && len(tt.want) == 0) {
				t.Errorf("Unknown = %q, want %q", f.Unknown, tt.want)
			}
		})
	}
}

// The structs cover every element of the samples that holds data; a new one would show up
// here first.
func TestSamplesHaveNoUnknownData(t *testing.T) {
	for _, kind := range []string{"profile", "reservation"} {
		for _, path := range sampleFiles(t, kind) {
			f, err := ParseFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Unknown) > 0 {
				t.Errorf("%s: unknown %q", path, f.Unknown)
			}
		}
	}
}
