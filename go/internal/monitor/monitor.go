// Package monitor builds reservation tracking (phase 20f): every reservation of the V5 future
// reservations extract followed into OPERA Cloud, from the job store and the saved read-back.
// Pure: no HTTP and no store access here (the CLI reads them, Refresh is its own step). The
// monitor never posts; each problem names the next step, which the user takes in the
// migration steps (changes reach OPERA Cloud through a new OXI export).
package monitor

import (
	"errors"
	"sort"
	"strings"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// Categories of a reservation that needs attention, in the order the first that applies wins.
const (
	KindCancelled = "cancelled" // cancelled in V5, still active in OPERA Cloud
	KindMissing   = "missing"   // not posted
	KindShare     = "share"     // share not joined
	KindDiffers   = "differs"   // posted with a discrepancy
	KindExtra     = "extra"     // only in OPERA Cloud
)

// Links name the screen where the next step is taken.
const (
	LinkPost   = "post"   // Step 5 Post
	LinkMap    = "map"    // Step 3 Map
	LinkReview = "review" // Step 4 Review (post options)
	LinkCheck  = "check"  // Step 2 Check (a new export into the folder)
	LinkCloud  = "cloud"  // OPERA Cloud itself
)

// Input is what the monitor compares.
type Input struct {
	Extract    []v5extract.Reservation
	Jobs       []store.Job // the job store's jobs (reservations are picked out)
	Readback   []store.Readback
	Ranges     []store.ReadbackRange
	RoomTypes  *mapping.File // RoomTypesMapping; nil: codes compared as they are
	Rates      *mapping.File // RatePlanMapping
	UseDefault bool          // the setting useDefaultMappingValue
	Since      []v5extract.Reservation
	HasSince   bool
	// ShareLegs are the job store's share records (37i, Share tracking).
	ShareLegs []store.ShareLegRow
	// KeyColumn is the setting extractIdColumn: the extract column that holds the posted
	// reservation IDs ("" = detected, phase 37h).
	KeyColumn string
}

// Field is one line of the comparison panel.
type Field struct {
	Name string `json:"name"`
	V5   string `json:"v5"`
	OC   string `json:"oc"`
	Same bool   `json:"same"`
}

// Row is one reservation that needs attention.
type Row struct {
	Kind           string   `json:"kind"`
	V5ID           string   `json:"v5Id,omitempty"`
	V5Confirmation string   `json:"v5Confirmation,omitempty"`
	OCID           string   `json:"ocId,omitempty"`
	OCConfirmation string   `json:"ocConfirmation,omitempty"`
	Arrival        string   `json:"arrival"`
	Departure      string   `json:"departure"`
	RoomType       string   `json:"roomType"` // "SK" or "SK → DK" when it differs
	Issue          string   `json:"issue"`
	Problems       []string `json:"problems"` // every problem of the reservation; Issue is them joined
	Next           string   `json:"next"`
	Link           string   `json:"link"`
	Fields         []Field  `json:"fields"`
	ByHand         bool     `json:"byHand,omitempty"` // made by hand in OPERA Cloud, told to the store (phase 23c/23d)
}

// Month counts the arrivals of one month.
type Month struct {
	Month     string `json:"month"` // YYYY-MM
	Count     int    `json:"count"`
	Attention int    `json:"attention"`
}

// Summary holds the stages of "Where every reservation is" and the count per category.
type Summary struct {
	InExtract     int            `json:"inExtract"`     // active lines (cancelled ones apart)
	CancelledInV5 int            `json:"cancelledInV5"` // cancelled lines of the extract
	Posted        int            `json:"posted"`
	ReadBackOK    int            `json:"readBackOk"`  // read back, no discrepancy
	NotReadBack   int            `json:"notReadBack"` // posted, arrival not in a Refresh yet
	NeedAttention int            `json:"needAttention"`
	ByKind        map[string]int `json:"byKind"`
	ByHand        int            `json:"byHand"` // posted reservations resolved by hand (`resolve apply`, phase 23d)
	Shares        ShareSummary   `json:"shares"` // Share tracking (37i); not in NeedAttention
}

// Change is a reservation that differs between the older and the newer extract.
type Change struct {
	ID           string   `json:"id"`
	Confirmation string   `json:"confirmation,omitempty"`
	Arrival      string   `json:"arrival"`
	Fields       []string `json:"fields,omitempty"`
}

// Since lists what changed in V5 since the older extract (a report only).
type Since struct {
	New       []Change `json:"new"`
	Changed   []Change `json:"changed"`
	Cancelled []Change `json:"cancelled"` // cancelled in the newer extract, or gone from it
}

// Tracking is the whole result.
type Tracking struct {
	FirstArrival string                `json:"firstArrival"`
	LastArrival  string                `json:"lastArrival"`
	Resorts      []string              `json:"resorts"`
	Summary      Summary               `json:"summary"`
	Months       []Month               `json:"months"`
	Rows         []Row                 `json:"rows"`
	Ranges       []store.ReadbackRange `json:"readback"`
	Since        *Since                `json:"since,omitempty"`
	Key          KeyChoice             `json:"key"`    // the extract column the reservations were linked on
	Shares       []ShareGroup          `json:"shares"` // Share tracking (37i): incomplete groups first
}

const none = "—"

// Track compares the extract with the job store and the read-back.
func Track(in Input) Tracking {
	l := newLinker(in.Jobs, in.Readback)
	creates, shares := l.creates, l.shares
	k := ChooseKey(in.Extract, in.Jobs, in.Readback, in.KeyColumn)
	t := Tracking{Ranges: in.Ranges, Rows: []Row{}, Resorts: []string{}, Key: k}
	t.Summary.ByKind = map[string]int{KindMissing: 0, KindDiffers: 0, KindShare: 0, KindExtra: 0, KindCancelled: 0}
	inExtract := map[string]bool{}
	resorts := map[string]bool{}
	months := map[string]*Month{}
	month := func(date string) *Month {
		m := date
		if len(m) >= 7 {
			m = m[:7]
		}
		if months[m] == nil {
			months[m] = &Month{Month: m}
		}
		return months[m]
	}
	for _, r := range in.Extract {
		inExtract[keyOf(k, r)] = true
		if r.Resort != "" {
			resorts[r.Resort] = true
		}
		if t.FirstArrival == "" || r.Arrival < t.FirstArrival {
			t.FirstArrival = r.Arrival
		}
		if r.Arrival > t.LastArrival {
			t.LastArrival = r.Arrival
		}
	}
	for _, r := range in.Extract {
		job, hasJob, rb, hasRB := l.find(keyOf(k, r))
		posted := (hasJob && job.Status == store.Done) || hasRB
		byHand := hasJob && job.Status == store.Done && job.Mark == store.MarkManual
		if cancelled(r.Status) {
			t.Summary.CancelledInV5++
			if hasRB && active(rb.Status) {
				t.add(month(r.Arrival), cancelledRow(r, rb, in))
			}
			continue
		}
		t.Summary.InExtract++
		m := month(r.Arrival)
		m.Count++
		if !posted {
			t.add(m, missingRow(r, job, hasJob))
			continue
		}
		t.Summary.Posted++
		if byHand {
			t.Summary.ByHand++
		}
		if !hasRB {
			if store.Covered(in.Ranges, r.Arrival) {
				row := postedRow(r, store.Readback{DstID: job.DstID}, false, in)
				row.ByHand = byHand
				row.Kind = KindDiffers
				row.Problems = []string{"not found in OPERA Cloud for its arrival date (cancelled or moved there?)"}
				row.Next = "Look the reservation up in OPERA Cloud; if it was cancelled there by mistake, send a new OXI export from V5 and post it (Step 2 Check, then Step 5 Post)."
				row.Link = LinkCheck
				t.add(m, row)
			} else {
				t.Summary.NotReadBack++
			}
			continue
		}
		row := postedRow(r, rb, true, in)
		row.ByHand = byHand
		share, isShare := shares[keyOf(k, r)]
		if isShare && share.Status != store.Done {
			row.Problems = append([]string{shareProblem(share)}, row.Problems...)
			row.Kind = KindShare
		} else if isShare && rb.Shared == 0 {
			row.Problems = append([]string{"OPERA Cloud shows no guest sharing this reservation"}, row.Problems...)
			row.Kind = KindShare
		}
		if len(row.Problems) == 0 {
			t.Summary.ReadBackOK++
			continue
		}
		if row.Kind == "" {
			row.Kind = KindDiffers
		}
		row.Next, row.Link = nextStep(row)
		t.add(m, row)
	}
	// Read-back rows no extract line explains: posted by the tool and gone from V5 (cancelled
	// in V5), or made in OPERA Cloud. Stays that began before the extract are not judged.
	for _, rb := range in.Readback {
		if !active(rb.Status) || (t.FirstArrival != "" && rb.Arrival < t.FirstArrival) {
			continue
		}
		src := l.source(rb)
		if src != "" && inExtract[src] {
			continue
		}
		_, posted := creates[src]
		row := cloudRow(rb, src, k)
		if src != "" && posted {
			row.Kind = KindCancelled
			row.Problems = []string{"posted by the tool, no longer in the V5 extract (cancelled in V5?)"}
			row.Next = "If V5 cancelled it, export the cancellation from V5 (OXI) and post it with Cancellation sync on (Step 4 Review), or cancel it in OPERA Cloud."
			row.Link = LinkReview
		} else {
			row.Kind = KindExtra
			row.Problems = []string{"not in the V5 extract (made in OPERA Cloud, e.g. during testing)"}
			row.Next = "Not from V5: if it is a test booking, cancel it in OPERA Cloud. The monitor never changes OPERA Cloud."
			row.Link = LinkCloud
		}
		row.Issue = strings.Join(row.Problems, "; ")
		t.Summary.ByKind[row.Kind]++
		t.Summary.NeedAttention++
		m := month(rb.Arrival)
		m.Attention++
		t.Rows = append(t.Rows, row)
	}
	for r := range resorts {
		t.Resorts = append(t.Resorts, r)
	}
	sort.Strings(t.Resorts)
	for _, m := range months {
		t.Months = append(t.Months, *m)
	}
	sort.Slice(t.Months, func(i, j int) bool { return t.Months[i].Month < t.Months[j].Month })
	sort.SliceStable(t.Rows, func(i, j int) bool {
		if t.Rows[i].Arrival != t.Rows[j].Arrival {
			return t.Rows[i].Arrival < t.Rows[j].Arrival // soonest arrivals matter most
		}
		return t.Rows[i].V5ID+t.Rows[i].OCID < t.Rows[j].V5ID+t.Rows[j].OCID
	})
	t.Shares, t.Summary.Shares = shareGroups(in, l, k)
	if in.HasSince {
		s := compareExtracts(in.Since, in.Extract)
		t.Since = &s
	}
	return t
}

func (t *Tracking) add(m *Month, row Row) {
	row.Issue = strings.Join(row.Problems, "; ")
	t.Rows = append(t.Rows, row)
	t.Summary.ByKind[row.Kind]++
	t.Summary.NeedAttention++
	m.Attention++
}

func cancelled(status string) bool {
	s := strings.ToUpper(status)
	return s == "CANCELLED" || s == "CANCELED"
}

// active tells whether a cloud status still holds a room.
func active(status string) bool {
	switch strings.ToUpper(strings.ReplaceAll(status, " ", "")) {
	case "CANCELLED", "CANCELED", "NOSHOW", "CHECKEDOUT":
		return false
	}
	return true
}

func missingRow(r v5extract.Reservation, j store.Job, hasJob bool) Row {
	row := Row{Kind: KindMissing, V5ID: r.ID, V5Confirmation: r.Confirmation, Arrival: r.Arrival, Departure: r.Departure,
		RoomType: r.RoomType}
	var problem string
	problem, row.Next, row.Link = missingReason(j, hasJob)
	row.Problems = []string{problem}
	row.Fields = fields(r, nil, nil)
	return row
}

// missingReason says why a reservation is not posted, its next step and the screen that takes
// it; Reservation tracking and Share tracking (37i) say the same.
func missingReason(j store.Job, hasJob bool) (problem, next, link string) {
	switch {
	case !hasJob:
		return "not in any posted export",
			"Export this reservation from V5 (OXI) into the migration folder, then Step 2 Check and Step 5 Post.", LinkCheck
	case j.Status == store.Failed:
		problem = firstLine(j.LastError)
		if problem == "" {
			problem = "the post failed"
		}
		return problem, "Fix the cause (mapping, cloud setup or the export), then post again in Step 5 Post: a failed reservation is tried again.", LinkPost
	case j.Status == store.Waiting:
		return "waits for " + j.WaitingOn,
			"Post what it waits for first (profiles, block, items); the next post in Step 5 sends it once they are in OPERA Cloud.", LinkPost
	case j.Status == store.Inflight:
		return "sent, the answer was not received (unfinished)",
			"Post again in Step 5: the tool reads OPERA Cloud first and never creates it twice.", LinkPost
	}
	return "not sent yet", "Post again in Step 5 Post (Post X records sends the rest in plan order).", LinkPost
}

func cancelledRow(r v5extract.Reservation, rb store.Readback, in Input) Row {
	row := postedRow(r, rb, true, in)
	row.Kind = KindCancelled
	row.Problems = []string{"cancelled in V5, still " + rb.Status + " in OPERA Cloud"}
	row.Next = "Export the cancellation from V5 (OXI) and post it with Cancellation sync on (Step 4 Review, then Step 5 Post)."
	row.Link = LinkReview
	return row
}

func shareProblem(j store.Job) string {
	switch j.Status {
	case store.Failed:
		if e := firstLine(j.LastError); e != "" {
			return "share not joined: " + e
		}
		return "share not joined: the combine failed"
	case store.Waiting:
		return "share not joined: waits for " + j.WaitingOn
	}
	return "share not joined yet"
}

// postedRow compares a posted reservation with its read-back; Problems lists the fields that
// differ.
func postedRow(r v5extract.Reservation, rb store.Readback, read bool, in Input) Row {
	row := Row{V5ID: r.ID, V5Confirmation: r.Confirmation, OCID: rb.DstID, OCConfirmation: rb.Confirmation,
		Arrival: r.Arrival, Departure: r.Departure, RoomType: r.RoomType}
	if !read {
		row.Fields = fields(r, nil, nil)
		return row
	}
	row.Fields = fields(r, &rb, &in)
	for _, f := range row.Fields {
		if !f.Same {
			row.Problems = append(row.Problems, strings.ToLower(f.Name[:1])+f.Name[1:]+" differs")
		}
	}
	held := row.Fields[2]
	if !held.Same {
		row.RoomType = held.V5 + " → " + held.OC
	}
	return row
}

// cloudRow is a read-back reservation no extract line explains; src is its posted ID, shown
// as the V5 confirmation when the hotel's OXI ID is CONFIRMATION_NO.
func cloudRow(rb store.Readback, src string, k KeyChoice) Row {
	row := Row{V5ID: src, OCID: rb.DstID, OCConfirmation: rb.Confirmation, Arrival: rb.Arrival, Departure: rb.Departure, RoomType: rb.RoomType,
		Fields: []Field{
			{Name: "Arrival", V5: none, OC: rb.Arrival}, {Name: "Departure", V5: none, OC: rb.Departure},
			{Name: "Room type", V5: none, OC: orNone(rb.RoomType)}, {Name: "Booked room type", V5: none, OC: orNone(rb.RoomTypeCharged)},
			{Name: "Block", V5: none, OC: orNone(rb.BlockCode)}, {Name: "Status", V5: none, OC: orNone(rb.Status)},
			{Name: "Rate code", V5: none, OC: orNone(rb.RateCode)},
		}}
	if k.Column == KeyConfirmation {
		row.V5ID, row.V5Confirmation = "", src
	}
	return row
}

// fields is the comparison panel: V5 as exported and OPERA Cloud as read back (nil: not read).
// Codes are compared after the mapping, as the post resolved them.
func fields(r v5extract.Reservation, rb *store.Readback, in *Input) []Field {
	v5 := []string{r.Arrival, r.Departure, r.RoomType, r.BookedRoomType, r.BlockCode, r.Status, r.RateCode}
	names := []string{"Arrival", "Departure", "Room type", "Booked room type", "Block", "Status", "Rate code"}
	out := make([]Field, len(names))
	for i, n := range names {
		out[i] = Field{Name: n, V5: orNone(v5[i]), OC: none}
	}
	if rb == nil {
		return out
	}
	oc := []string{rb.Arrival, rb.Departure, rb.RoomType, rb.RoomTypeCharged, rb.BlockCode, rb.Status, rb.RateCode}
	for i := range out {
		out[i].OC = orNone(oc[i])
	}
	out[0].Same = r.Arrival == rb.Arrival
	out[1].Same = r.Departure == rb.Departure
	out[2].Same = codeMatches(in.RoomTypes, r.RoomType, rb.RoomType, in.UseDefault)
	out[3].Same = codeMatches(in.RoomTypes, r.BookedRoomType, rb.RoomTypeCharged, in.UseDefault)
	out[4].Same = strings.EqualFold(r.BlockCode, rb.BlockCode)
	out[5].Same = strings.EqualFold(r.Status, rb.Status)
	out[6].Same = codeMatches(in.Rates, r.RateCode, rb.RateCode, in.UseDefault)
	return out
}

// codeMatches tells whether the cloud code is what the post makes of the V5 code (hard rule 4):
// the explicit mapping, else the same code, else the default value when it is allowed. An
// empty V5 code matches an empty cloud code only.
func codeMatches(f *mapping.File, v5, oc string, useDefault bool) bool {
	v5, oc = strings.TrimSpace(v5), strings.TrimSpace(oc)
	if v5 == "" || oc == "" {
		return v5 == oc
	}
	if f == nil {
		return strings.EqualFold(v5, oc)
	}
	res, err := f.Resolve(v5, nil, false)
	if err == nil {
		return strings.EqualFold(res.Code, oc)
	}
	if !errors.Is(err, mapping.ErrUnmapped) {
		return false // ambiguous mapping: never a match
	}
	return strings.EqualFold(v5, oc) || (useDefault && f.DefaultValue != "" && strings.EqualFold(f.DefaultValue, oc))
}

// nextStep is the instruction for a posted reservation, by its first problem.
func nextStep(row Row) (string, string) {
	if row.Kind == KindShare {
		return "Post again with Combine shares on (Step 4 Review, then Step 5 Post). A join OPERA Cloud refuses (dates or rate differ): align both legs in V5 and send a new OXI export.", LinkReview
	}
	for _, f := range row.Fields {
		if f.Same {
			continue
		}
		switch f.Name {
		case "Room type", "Booked room type", "Rate code":
			return "Check the " + strings.ToLower(f.Name) + " mapping (Step 3 Map). If the mapping is right, the change was made after the export: send a new OXI export from V5 and post it with Update changed records on.", LinkMap
		case "Status":
			return "V5 " + f.V5 + " was posted as " + f.OC + ": check the status rule; a change in V5 reaches OPERA Cloud through a new OXI export, posted with Update changed records on.", LinkReview
		}
	}
	return "Changed in V5 after the export: send a new OXI export of this reservation and post it with Update changed records on (Step 2 Check, Step 4 Review, Step 5 Post).", LinkCheck
}

func compareExtracts(older, newer []v5extract.Reservation) Since {
	s := Since{New: []Change{}, Changed: []Change{}, Cancelled: []Change{}}
	old := map[string]v5extract.Reservation{}
	for _, r := range older {
		old[r.ID] = r
	}
	seen := map[string]bool{}
	for _, r := range newer {
		seen[r.ID] = true
		o, ok := old[r.ID]
		c := Change{ID: r.ID, Confirmation: r.Confirmation, Arrival: r.Arrival}
		switch {
		case !ok && !cancelled(r.Status):
			s.New = append(s.New, c)
		case cancelled(r.Status) && (!ok || !cancelled(o.Status)):
			s.Cancelled = append(s.Cancelled, c)
		case ok:
			c.Fields = changedFields(o, r)
			if len(c.Fields) > 0 {
				s.Changed = append(s.Changed, c)
			}
		}
	}
	for _, o := range older {
		// Gone from the newer extract: cancelled, or arrived before its first date (not news).
		if !seen[o.ID] && !cancelled(o.Status) && (len(newer) == 0 || o.Arrival >= firstArrival(newer)) {
			s.Cancelled = append(s.Cancelled, Change{ID: o.ID, Confirmation: o.Confirmation, Arrival: o.Arrival, Fields: []string{"gone from the newer extract"}})
		}
	}
	return s
}

func changedFields(a, b v5extract.Reservation) []string {
	var out []string
	add := func(name, x, y string) {
		if x != y {
			out = append(out, name)
		}
	}
	add("arrival", a.Arrival, b.Arrival)
	add("departure", a.Departure, b.Departure)
	add("room type", a.RoomType, b.RoomType)
	add("booked room type", a.BookedRoomType, b.BookedRoomType)
	add("block", a.BlockCode, b.BlockCode)
	add("status", a.Status, b.Status)
	add("rate code", a.RateCode, b.RateCode)
	return out
}

func firstArrival(rs []v5extract.Reservation) string {
	f := ""
	for _, r := range rs {
		if f == "" || r.Arrival < f {
			f = r.Arrival
		}
	}
	return f
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return none
	}
	return s
}

// firstLine keeps an error short for the table (the run's problems hold the whole text).
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
