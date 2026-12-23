package monitor

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"
)

// The in-house guests in the completion gate (phase 62g, F-01 to F-03, decisions.md 2026-12-23).
// The check passes when the V5 in-house extract and OPERA Cloud's in-house list, read after the
// last post and the extract, show the same guests; when the differences were accepted with a
// reason; or when the hotel says it has no guests in house and nothing says otherwise.

// InHouseState is what Verify knows of the in-house guests.
type InHouseState struct {
	// Result compares the in-house extract with the job store and the last in-house read; without
	// an extract it has no V5 lines. nil: not compared.
	Result    *InHouse
	Extract   bool      // an in-house extract is chosen
	ReadAt    time.Time // the last in-house read (zero: never)
	ReadCount int       // reservations in house in OPERA Cloud at that read
	LastPost  time.Time // the last live post
	// ExtractTime is the in-house extract's modification time.
	ExtractTime time.Time
	CheckIns    int    // check-in jobs of the store, whatever their status
	NoGuests    bool   // marked by the hotel: no guests in house
	Accepted    bool   // exactly these differences were accepted
	Reason      string // why
	Error       string // the job store cannot be read
}

// Situations of the in-house check.
const (
	InHouseUnknown   = "unknown"   // the job store cannot be read
	InHouseInUse     = "inUse"     // marked no guests in house, but there are
	InHouseNoExtract = "noExtract" // neither an extract nor the mark
	InHouseStale     = "stale"     // OPERA Cloud's in-house list not read since a post or the extract
	InHouseNone      = "noGuests"  // passes
	InHouseMatches   = "matches"   // passes
	InHouseAccepted  = "accepted"  // passes
	InHouseDiffers   = "differs"   // may be accepted
)

// InHouseCheck is the outcome.
type InHouseCheck struct {
	Situation string `json:"situation"`
	Pass      bool   `json:"pass"`
	Detail    string `json:"detail"`
}

// inHouseOpen are the rows that keep the check open, in the order they are named.
var inHouseOpen = []struct{ state, text string }{
	{InNotPosted, "not posted"},
	{InCheckInOpen, "not checked in"},
	{InNotInHouse, "not in house"},
	{InShare, "share not joined"},
	{InDiffers, "with a difference"},
	{InExtra, "in house only in OPERA Cloud"},
	{InNotRead, "not read back"},
}

// OpenInHouse tells whether a row keeps the in-house check open.
func OpenInHouse(state string) bool { return inAttention[state] || state == InNotRead }

// Decide applies the rule of phase 62g; the first case that applies decides, so neither the mark
// nor an acceptance hides a guest or rests on an old read.
func (s InHouseState) Decide() InHouseCheck {
	var c InHouseCheck
	var sum InHouseSummary
	if s.Result != nil {
		sum = s.Result.Summary
	}
	switch {
	case s.Error != "":
		c.Situation, c.Detail = InHouseUnknown, "The job store could not be read: "+s.Error
	case s.NoGuests && (s.CheckIns > 0 || sum.InV5 > 0 || s.ReadCount > 0):
		var why []string
		if sum.InV5 > 0 {
			why = append(why, "V5 has "+plural(sum.InV5, "guest", "guests")+" in house")
		}
		if s.ReadCount > 0 {
			why = append(why, "OPERA Cloud had "+plural(s.ReadCount, "reservation", "reservations")+" in house at the last read")
		}
		if s.CheckIns > 0 {
			why = append(why, "the job store has "+plural(s.CheckIns, "check-in", "check-ins"))
		}
		c.Situation, c.Detail = InHouseInUse, "Marked as no guests in house, but "+joinStrings(why)+"."
	case !s.NoGuests && !s.Extract:
		c.Situation = InHouseNoExtract
		c.Detail = "Choose the V5 in-house extract in Reservation tracking, In-house reservations, or mark that the hotel has no guests in house."
	case s.ReadAt.IsZero():
		c.Situation, c.Detail = InHouseStale, "OPERA Cloud's in-house list never read: Read back again."
	case !s.LastPost.IsZero() && !s.ReadAt.After(s.LastPost):
		c.Situation, c.Detail = InHouseStale, "OPERA Cloud's in-house list read before the last post: Read back again."
	case !s.NoGuests && !s.ReadAt.After(s.ExtractTime):
		c.Situation, c.Detail = InHouseStale, "OPERA Cloud's in-house list read before the extract: Read back again."
	case s.NoGuests:
		c.Situation, c.Pass = InHouseNone, true
		c.Detail = "No guests in house, read " + s.ReadAt.Local().Format("02 Jan 15:04") + "."
	case s.Result == nil:
		c.Situation, c.Detail = InHouseUnknown, "The in-house guests were not compared."
	case sum.NeedAttention == 0 && sum.NotRead == 0:
		c.Situation, c.Pass = InHouseMatches, true
		c.Detail = plural(sum.OK, "guest", "guests") + " in house as in V5, read " + s.ReadAt.Local().Format("02 Jan 15:04") + "."
	case s.Accepted:
		c.Situation, c.Pass = InHouseAccepted, true
		c.Detail = s.differences() + ", accepted: " + s.Reason
	default:
		c.Situation, c.Detail = InHouseDiffers, s.differences()+"."
	}
	return c
}

// differences names the open rows per state: "2 reservations not posted; 1 reservation in house
// only in OPERA Cloud".
func (s InHouseState) differences() string {
	var parts []string
	for _, o := range inHouseOpen {
		if n := s.Result.Summary.ByState[o.state]; n > 0 {
			parts = append(parts, plural(n, "reservation ", "reservations ")+o.text)
		}
	}
	return joinStrings(parts)
}

// InHouseFingerprint identifies the open rows: their state, IDs and differing values. The issue
// texts are left out, so a reworded error does not ask again.
func InHouseFingerprint(rows []InHouseRow) string {
	var lines []string
	for _, r := range rows {
		if !OpenInHouse(r.State) {
			continue
		}
		parts := []string{r.State, r.V5ID, r.V5Confirmation, r.OCID, r.Arrival, r.Departure}
		for _, f := range r.Fields {
			if !f.Same {
				parts = append(parts, f.Name+"="+f.V5+">"+f.OC)
			}
		}
		lines = append(lines, strings.Join(parts, "\x00"))
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// inHouseCheck is the gate's line.
func inHouseCheck(in GateInput) GateCheck {
	d := in.InHouse.Decide()
	return GateCheck{ID: CheckInHouse, Label: "In house matches V5", Pass: d.Pass, Detail: d.Detail, Link: LinkInHouse}
}
