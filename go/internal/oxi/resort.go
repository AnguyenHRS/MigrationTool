package oxi

import "strings"

// Resort is the V5 resort of the file's own record: mfResort of a profile, hotelCode of a
// reservation, block, stay, rate, restriction or package (the hotel the export was made for);
// "" when it has none. Profiles inside a reservation or block file are not looked at: in a
// chain they may carry the resort where the profile was made (phase 50).
func (f *File) Resort() string {
	var r string
	switch {
	case f.Profile != nil:
		r = f.Profile.Resort
	case f.Reservation != nil:
		r = f.Reservation.HotelCode
	case f.Block != nil:
		r = f.Block.HotelCode
	case f.Stay != nil:
		r = f.Stay.HotelCode
	case f.Rate != nil:
		r = f.Rate.HotelCode
	case f.Restriction != nil:
		r = f.Restriction.HotelCode
	case f.Package != nil:
		r = f.Package.HotelCode
	}
	return strings.TrimSpace(r)
}
