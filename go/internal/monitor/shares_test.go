package monitor

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

func leg(src string, rated bool, partners ...string) store.ShareLegRow {
	return store.ShareLegRow{SrcID: src, Partners: partners, Rated: rated}
}

func combine(src string, status store.Status, dst string) store.Job {
	return store.Job{Entity: store.EntityReservation, SrcID: src, Step: store.StepCombineShare, Status: status, DstID: dst}
}

// line is an extract line found by its CONFIRMATION_NO (the PMSID).
func line(id, arrival string) v5extract.Reservation {
	return v5extract.Reservation{ID: "R" + id, Confirmation: id, Status: "RESERVED", Arrival: arrival, Departure: "2026-12-31"}
}

// TestShareGroups: one share per case; the group's legs as "V5:state:reason" and its counts.
func TestShareGroups(t *testing.T) {
	cases := []struct {
		name     string
		lines    []v5extract.Reservation
		legs     []store.ShareLegRow
		jobs     []store.Job
		readback []store.Readback
		main     string
		mainOC   string
		joined   string // "joined/expected"
		complete bool
		want     []string // "V5:state" or "V5:state:reason part"
		note     bool     // CloudNote expected
		reason   string   // part of the group's Reason
	}{
		{name: "complete pair",
			lines:    []v5extract.Reservation{line("1", "2026-12-01"), line("2", "2026-12-01")},
			legs:     []store.ShareLegRow{leg("1", true, "2"), leg("2", false, "1")},
			jobs:     []store.Job{done("1", "901"), done("2", "902"), combine("2", store.Done, "901")},
			readback: []store.Readback{rb("901", "1", "2026-12-01", "2026-12-31", "SK", "SK", "BAR", "", "Reserved", 1)},
			main:     "1", mainOC: "901", joined: "1/1", complete: true, want: []string{"2:joined"}},
		{name: "in-house main with 3 embedded sharers",
			lines: []v5extract.Reservation{line("10", "2026-12-05"), line("11", "2026-12-05"), line("12", "2026-12-05"), line("13", "2026-12-05")},
			legs:  []store.ShareLegRow{leg("10", false, "11", "12", "13"), leg("11", false, "10"), leg("12", false, "10"), leg("13", false, "10")},
			jobs: []store.Job{done("10", "910"),
				{Entity: store.EntityReservation, SrcID: "11", Step: store.StepCreate, Status: store.Failed, LastError: "PMSID refused: already used\ndetail"},
				done("12", "912"), {Entity: store.EntityReservation, SrcID: "12", Step: store.StepCombineShare, Status: store.Waiting, WaitingOn: "10"},
				done("13", "913"), combine("13", store.Done, "910")},
			main: "10", mainOC: "910", joined: "1/3",
			want: []string{"11:notPosted:PMSID refused: already used", "12:combineNotDone:share not joined: waits for 10", "13:joined"}},
		{name: "in-house main named by partners, nothing combined",
			lines: []v5extract.Reservation{line("15", "2026-12-06"), line("16", "2026-12-06"), line("17", "2026-12-06")},
			legs:  []store.ShareLegRow{leg("15", false, "16", "17"), leg("16", false, "15"), leg("17", false, "15")},
			jobs:  []store.Job{done("15", "915"), done("16", "916"), done("17", "917")},
			main:  "15", mainOC: "915", joined: "0/2",
			want: []string{"16:combineNotDone:no combine was run", "17:combineNotDone"}},
		{name: "broken join",
			lines: []v5extract.Reservation{line("20", "2026-12-02"), line("21", "2026-12-02")},
			legs:  []store.ShareLegRow{leg("20", true, "21"), leg("21", false, "20")},
			jobs: []store.Job{done("20", "920"), done("21", "921"),
				{Entity: store.EntityReservation, SrcID: "21", Step: store.StepCombineShare, Status: store.Done, DstID: "920", Mark: store.MarkShareBroken}},
			main: "20", mainOC: "920", joined: "0/1", want: []string{"21:joinBroken"}},
		{name: "leg joined to another main",
			lines: []v5extract.Reservation{line("30", "2026-12-03"), line("31", "2026-12-03"), line("32", "2026-12-03")},
			legs:  []store.ShareLegRow{leg("30", true, "31", "32"), leg("31", false, "30", "32"), leg("32", false, "30", "31")},
			jobs: []store.Job{done("30", "930"), done("31", "931"), done("32", "932"), done("39", "939"),
				combine("31", store.Done, "930"), combine("32", store.Done, "939")},
			main: "30", mainOC: "930", joined: "1/2", want: []string{"31:joined", "32:otherMain:939"}},
		{name: "main not known",
			lines:  []v5extract.Reservation{line("40", "2026-12-04"), line("41", "2026-12-04")},
			legs:   []store.ShareLegRow{leg("40", false, "41"), leg("41", false, "40")},
			jobs:   []store.Job{done("40", "940"), done("41", "941")},
			joined: "0/1", want: []string{"40:mainUnknown", "41:mainUnknown"}, reason: "main leg not known"},
		{name: "main shared differs from joined",
			lines:    []v5extract.Reservation{line("50", "2026-12-07"), line("51", "2026-12-07")},
			legs:     []store.ShareLegRow{leg("50", true, "51"), leg("51", false, "50")},
			jobs:     []store.Job{done("50", "950"), done("51", "951"), combine("51", store.Done, "950")},
			readback: []store.Readback{rb("950", "50", "2026-12-07", "2026-12-31", "SK", "SK", "BAR", "", "Reserved", 0)},
			main:     "50", mainOC: "950", joined: "1/1", complete: true, want: []string{"51:joined"}, note: true},
		{name: "store older than v10 (derived rows)", // main rated with its joined legs, each leg naming the main
			lines: []v5extract.Reservation{line("60", "2026-12-08"), line("61", "2026-12-08"), line("62", "2026-12-08")},
			legs:  []store.ShareLegRow{leg("60", true, "61", "62"), leg("61", false, "60", "62"), leg("62", false, "60", "61")},
			jobs:  []store.Job{done("60", "960"), done("61", "961"), done("62", "962"), combine("61", store.Done, "960"), combine("62", store.Done, "960")},
			main:  "60", mainOC: "960", joined: "2/2", complete: true, want: []string{"61:joined", "62:joined"}},
		{name: "main leg not posted",
			lines: []v5extract.Reservation{line("70", "2026-12-09"), line("71", "2026-12-09")},
			legs:  []store.ShareLegRow{leg("70", true, "71"), leg("71", false, "70")},
			jobs: []store.Job{{Entity: store.EntityReservation, SrcID: "70", Step: store.StepCreate, Status: store.Failed, LastError: "rate code closed"},
				done("71", "971"), {Entity: store.EntityReservation, SrcID: "71", Step: store.StepCombineShare, Status: store.Waiting, WaitingOn: "70"}},
			main: "70", joined: "0/1", want: []string{"71:combineNotDone"}, reason: "main leg not posted: rate code closed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := Track(Input{Extract: c.lines, Jobs: c.jobs, Readback: c.readback, ShareLegs: c.legs, KeyColumn: KeyConfirmation})
			if len(tr.Shares) != 1 {
				t.Fatalf("groups %+v", tr.Shares)
			}
			g := tr.Shares[0]
			if g.MainV5 != c.main || g.MainOC != c.mainOC || g.Complete != c.complete {
				t.Errorf("main %q %q complete %v", g.MainV5, g.MainOC, g.Complete)
			}
			if got := strconv.Itoa(g.Joined) + "/" + strconv.Itoa(g.Expected); got != c.joined {
				t.Errorf("joined %s, want %s", got, c.joined)
			}
			if len(g.Legs) != len(c.want) {
				t.Fatalf("legs %+v", g.Legs)
			}
			for i, w := range c.want {
				p := strings.SplitN(w, ":", 3)
				l := g.Legs[i]
				if l.V5 != p[0] || l.State != p[1] || (len(p) == 3 && !strings.Contains(l.Reason, p[2])) {
					t.Errorf("leg %d = %+v, want %s", i, l, w)
				}
				if l.State != LegJoined && (l.Next == "" || l.Link == "") {
					t.Errorf("leg %s has no next step", l.V5)
				}
			}
			if (g.CloudNote != "") != c.note {
				t.Errorf("cloud note %q", g.CloudNote)
			}
			if !strings.Contains(g.Reason, c.reason) || (c.reason == "" && g.Reason != "") {
				t.Errorf("reason %q", g.Reason)
			}
			s := tr.Summary.Shares
			if s.Groups != 1 || (s.Complete == 1) != c.complete || s.LegsMissing != g.Expected-g.Joined && !c.complete {
				t.Errorf("summary %+v", s)
			}
		})
	}
}

// TestShareGroupsOrder: incomplete groups first, then by arrival; a share with no leg in the
// extract is still judged, its arrival from the read-back, else last.
func TestShareGroupsOrder(t *testing.T) {
	in := Input{KeyColumn: KeyConfirmation,
		Extract: []v5extract.Reservation{line("1", "2026-12-01"), line("2", "2026-12-01"), line("3", "2026-12-20"), line("4", "2026-12-20"), line("5", "2026-12-10"), line("6", "2026-12-10")},
		ShareLegs: []store.ShareLegRow{leg("1", true, "2"), leg("2", false, "1"), leg("3", true, "4"), leg("4", false, "3"),
			leg("5", true, "6"), leg("6", false, "5"), leg("8", true, "9"), leg("9", false, "8")},
		Jobs: []store.Job{done("1", "901"), done("2", "902"), combine("2", store.Done, "901"),
			done("3", "903"), done("4", "904"), done("5", "905"), done("6", "906"),
			done("8", "908"), done("9", "909"), done("11", "911"), done("12", "912")},
	}
	in.ShareLegs = append(in.ShareLegs, leg("11", true, "12"), leg("12", false, "11"))
	in.Readback = []store.Readback{rb("911", "11", "2026-12-15", "2026-12-16", "SK", "SK", "BAR", "", "Reserved", 0)}
	tr := Track(in)
	var got []string
	for _, g := range tr.Shares {
		got = append(got, g.MainV5)
	}
	if !reflect.DeepEqual(got, []string{"5", "11", "3", "8", "1"}) {
		t.Errorf("order %v", got)
	}
	if s := tr.Summary.Shares; s != (ShareSummary{Groups: 5, Complete: 1, Incomplete: 4, LegsMissing: 4}) {
		t.Errorf("summary %+v", s)
	}
}

// TestShareGroupsLeaveTrackingAlone: the share records change nothing in Reservation tracking's
// rows and counts (a main leg missing legs shows only on Share tracking).
func TestShareGroupsLeaveTrackingAlone(t *testing.T) {
	in := fixture(t)
	before := Track(in)
	in.ShareLegs = []store.ShareLegRow{leg("7900007", true, "7900008"), leg("7900008", false, "7900007")}
	after := Track(in)
	if !reflect.DeepEqual(before.Rows, after.Rows) || !reflect.DeepEqual(before.Summary.ByKind, after.Summary.ByKind) ||
		before.Summary.NeedAttention != after.Summary.NeedAttention {
		t.Errorf("tracking changed:\n%+v\n%+v", before.Summary, after.Summary)
	}
	if len(before.Shares) != 0 || len(after.Shares) != 1 {
		t.Errorf("shares %d → %d", len(before.Shares), len(after.Shares))
	}
}

// TestShareGroupsCancelledLegs (phase 58b): a share of 3 whose main guest V5 cancelled, the
// sharers cancelled with it by the cancel post-phase (cancel jobs done, combine jobs kept), is
// not reported as missing legs; the extract holds only the cancelled main guest.
func TestShareGroupsCancelledLegs(t *testing.T) {
	cancel := func(src, number string) store.Job {
		return store.Job{Entity: store.EntityReservation, SrcID: src, Step: store.StepCancel, Status: store.Done, DstID: number}
	}
	main := line("30", "2026-12-20")
	main.Status = "CANCELLED"
	in := Input{KeyColumn: KeyConfirmation, Extract: []v5extract.Reservation{main},
		ShareLegs: []store.ShareLegRow{leg("30", true, "31", "32"), leg("31", false, "30", "32"), leg("32", false, "30", "31")},
		Jobs: []store.Job{done("30", "930"), done("31", "931"), done("32", "932"), combine("31", store.Done, "930"), combine("32", store.Done, "930"),
			cancel("30", "7480584"), cancel("31", "26968389"), cancel("32", "26968390")},
	}
	tr := Track(in)
	if s := tr.Summary.Shares; s != (ShareSummary{Groups: 1, Complete: 1}) || len(tr.Shares) != 1 || tr.Shares[0].MainV5 != "30" {
		t.Errorf("summary %+v, shares %+v", s, tr.Shares)
	}
}
