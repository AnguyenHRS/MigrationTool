package monitor

import (
	"fmt"
	"sort"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// Share tracking (phase 37i): each V5 share as one group, its main leg and how many of the
// other legs are joined to it in OPERA Cloud, with the reason for every leg that is not. Pure,
// from the job store's share records (share_legs), its jobs and the saved read-back. A main leg
// still missing legs shows only here: Reservation tracking's share rows and the Verify gate do
// not count it.

// States of a leg other than the main one, in the order the first that applies wins.
const (
	LegNotPosted      = "notPosted"      // the leg itself is not in OPERA Cloud
	LegCombineNotDone = "combineNotDone" // posted, not joined yet (combine waiting, failed or not run)
	LegJoinBroken     = "joinBroken"     // joined once, broken in OPERA Cloud since (18k)
	LegOtherMain      = "otherMain"      // joined to another main leg
	LegJoined         = "joined"
	LegMainUnknown    = "mainUnknown" // posted, but the group's main leg is not known
)

// ShareLeg is one leg of a share other than the main one.
type ShareLeg struct {
	V5     string `json:"v5"`
	OC     string `json:"oc,omitempty"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Next   string `json:"next,omitempty"`
	Link   string `json:"link,omitempty"`
}

// ShareGroup is one V5 share: the main leg and the legs joined, or to join, to it.
type ShareGroup struct {
	MainV5      string     `json:"mainV5,omitempty"`
	MainOC      string     `json:"mainOc,omitempty"`
	Arrival     string     `json:"arrival"`
	Expected    int        `json:"expected"` // legs other than the main one
	Joined      int        `json:"joined"`
	Complete    bool       `json:"complete"`
	Legs        []ShareLeg `json:"legs"`
	CloudShared int        `json:"cloudShared"`         // sharers OPERA Cloud shows on the main leg (read-back)
	CloudNote   string     `json:"cloudNote,omitempty"` // when CloudShared differs from Joined
	Reason      string     `json:"reason,omitempty"`    // main not known, or main not posted
}

// ShareSummary counts the groups for the banner of Share tracking.
type ShareSummary struct {
	Groups      int `json:"groups"`
	Complete    int `json:"complete"`
	Incomplete  int `json:"incomplete"`
	LegsMissing int `json:"legsMissing"` // legs not joined yet, over the incomplete groups
}

// shareGroups builds a group for every share the job store records. The records exist only for
// reservations this migration posted, so none is left out, even when the extract does not
// hold its legs (an older or another hotel's extract): the arrival is then the read-back's.
func shareGroups(in Input, l *linker, k KeyChoice) ([]ShareGroup, ShareSummary) {
	lines := map[string]v5extract.Reservation{}
	for _, r := range in.Extract {
		lines[keyOf(k, r)] = r
	}
	rated := map[string]bool{}
	partners := map[string][]string{}
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if parent[x] == "" || parent[x] == x {
			parent[x] = x
			return x
		}
		parent[x] = find(parent[x])
		return parent[x]
	}
	for _, r := range in.ShareLegs {
		rated[r.SrcID] = r.Rated
		partners[r.SrcID] = r.Partners
		for _, p := range r.Partners {
			if p == "" {
				continue
			}
			if a, b := find(r.SrcID), find(p); a != b {
				parent[a] = b
			}
		}
		find(r.SrcID)
	}
	members := map[string][]string{}
	for id := range parent {
		members[find(id)] = append(members[find(id)], id)
	}
	out := []ShareGroup{}
	var sum ShareSummary
	for _, legs := range members {
		sort.Strings(legs)
		g := shareGroup(legs, rated, partners, lines, l)
		sum.Groups++
		if g.Complete {
			sum.Complete++
		} else {
			sum.Incomplete++
			sum.LegsMissing += g.Expected - g.Joined
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Complete != b.Complete {
			return !a.Complete
		}
		if a.Arrival != b.Arrival { // soonest first, an unknown arrival last
			return b.Arrival == "" || (a.Arrival != "" && a.Arrival < b.Arrival)
		}
		return a.MainV5+a.Legs[0].V5 < b.MainV5+b.Legs[0].V5
	})
	return out, sum
}

// shareGroup judges one group; legs are its V5 IDs, sorted.
func shareGroup(legs []string, rated map[string]bool, partners map[string][]string, lines map[string]v5extract.Reservation, l *linker) ShareGroup {
	main := mainLeg(legs, rated, partners, l)
	g := ShareGroup{MainV5: main, Legs: []ShareLeg{}}
	mainRB, mainRead := store.Readback{}, false
	if main != "" {
		job, hasJob, rb, hasRB := l.find(main)
		mainRB, mainRead = rb, hasRB
		switch {
		case hasJob && job.Status == store.Done && job.DstID != "":
			g.MainOC = job.DstID
		case hasRB:
			g.MainOC = rb.DstID
		default:
			problem, _, _ := missingReason(job, hasJob)
			g.Reason = "main leg not posted: " + problem
		}
	} else {
		g.Reason = "main leg not known: no leg is combined, and the share records name no single main leg (rate amount or partners)"
	}
	for _, id := range legs {
		if id == main {
			continue
		}
		leg := shareLeg(id, main, g.MainOC, l)
		if leg.State == LegJoined {
			g.Joined++
		}
		g.Legs = append(g.Legs, leg)
	}
	g.Expected = len(g.Legs)
	if main == "" {
		g.Expected = len(legs) - 1
	}
	g.Complete = main != "" && g.MainOC != "" && g.Joined == g.Expected
	g.Arrival = groupArrival(main, legs, lines, mainRB, mainRead, l)
	if mainRead {
		g.CloudShared = mainRB.Shared
		if mainRB.Shared != g.Joined {
			g.CloudNote = fmt.Sprintf("OPERA Cloud shows %d guest(s) sharing the main leg, %d leg(s) joined here: read OPERA Cloud back again, or check the share there.", mainRB.Shared, g.Joined)
		}
	}
	return g
}

// mainLeg is the leg the others join: the one whose cloud ID the combine jobs joined to (the
// most named), else the only rated leg, else the only leg whose partners name every other leg
// (an in-house message names the main leg's sharers there). "" when none is known.
func mainLeg(legs []string, rated map[string]bool, partners map[string][]string, l *linker) string {
	in := map[string]bool{}
	for _, id := range legs {
		in[id] = true
	}
	count := map[string]int{}
	for _, id := range legs {
		if j, ok := l.shares[id]; ok && j.DstID != "" {
			if src := l.byDst[j.DstID]; in[src] {
				count[src]++
			}
		}
	}
	best := ""
	for _, id := range legs { // sorted, so a tie goes to the lower V5 ID
		if count[id] > count[best] {
			best = id
		}
	}
	if best != "" {
		return best
	}
	if one := only(legs, func(id string) bool { return rated[id] }); one != "" {
		return one
	}
	return only(legs, func(id string) bool {
		named := map[string]bool{}
		for _, p := range partners[id] {
			named[p] = true
		}
		for _, o := range legs {
			if o != id && !named[o] {
				return false
			}
		}
		return true
	})
}

// only is the one leg that passes ok, "" when none or several do.
func only(legs []string, ok func(string) bool) string {
	found := ""
	for _, id := range legs {
		if ok(id) {
			if found != "" {
				return ""
			}
			found = id
		}
	}
	return found
}

// shareLeg gives a leg other than the main one its state.
func shareLeg(id, main, mainOC string, l *linker) ShareLeg {
	job, hasJob, rb, hasRB := l.find(id)
	leg := ShareLeg{V5: id}
	switch {
	case hasJob && job.Status == store.Done && job.DstID != "":
		leg.OC = job.DstID
	case hasRB:
		leg.OC = rb.DstID
	}
	if !(hasJob && job.Status == store.Done) && !hasRB {
		leg.State = LegNotPosted
		leg.Reason, leg.Next, leg.Link = missingReason(job, hasJob)
		return leg
	}
	if main == "" {
		leg.State = LegMainUnknown
		leg.Reason = "the main leg of this share is not known"
		leg.Next = "Check the share in V5: export the main leg (the one with the rate) again and post it (Step 2 Check, then Step 5 Post)."
		leg.Link = LinkCheck
		return leg
	}
	comb, hasComb := l.shares[id]
	switch {
	case !hasComb:
		leg.State = LegCombineNotDone
		leg.Reason = "share not joined yet: no combine was run"
		leg.Next = "Turn Combine shares on in Step 4 Review, then post again in Step 5 Post."
		leg.Link = LinkReview
	case comb.ShareBroken():
		leg.State = LegJoinBroken
		leg.Reason = "joined once, the share was broken in OPERA Cloud since"
		leg.Next = "If V5 still shares it, post again in Step 5 Post: the combine joins it again."
		leg.Link = LinkPost
	case comb.Status != store.Done:
		leg.State = LegCombineNotDone
		leg.Reason = shareProblem(comb)
		leg.Next = "Post again in Step 5 Post once the main leg is in OPERA Cloud: a waiting or failed combine is tried again."
		leg.Link = LinkPost
	case comb.DstID != mainOC:
		leg.State = LegOtherMain
		leg.Reason = "joined to OPERA Cloud reservation " + comb.DstID + ", not to the main leg " + orNone(mainOC)
		leg.Next = "Check the share in OPERA Cloud; the monitor never changes OPERA Cloud."
		leg.Link = LinkCloud
	default:
		leg.State = LegJoined
	}
	return leg
}

// groupArrival is the main leg's arrival (extract, else read-back), else the earliest arrival
// of the group's legs (extract, else read-back).
func groupArrival(main string, legs []string, lines map[string]v5extract.Reservation, mainRB store.Readback, mainRead bool, l *linker) string {
	if r, ok := lines[main]; ok && main != "" {
		return r.Arrival
	}
	if mainRead && mainRB.Arrival != "" {
		return mainRB.Arrival
	}
	first := ""
	for _, id := range legs {
		a := lines[id].Arrival
		if a == "" {
			_, _, rb, _ := l.find(id)
			a = rb.Arrival
		}
		if a != "" && (first == "" || a < first) {
			first = a
		}
	}
	return first
}
