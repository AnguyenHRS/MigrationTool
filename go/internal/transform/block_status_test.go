package transform

import (
	"reflect"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
)

func TestStatusPath(t *testing.T) {
	flow := map[string][]string{
		"INQ":  {"PRO", "TENT", "ALLO", "CXL"},
		"PRO":  {"TENT", "ALLO", "DEF"},
		"TENT": {"DEF", "ACT"},
		"DEF":  {"ACT", "CXL"},
		"ALLO": {"ACT"},
		"ACT":  nil,
		"CXL":  nil,
	}
	cases := []struct {
		name     string
		from, to string
		want     []string
		ok       bool
	}{
		{"same status", "INQ", "INQ", nil, true},
		{"direct hop", "INQ", "TENT", []string{"TENT"}, true},
		{"two hops, first by the flow's order", "INQ", "DEF", []string{"PRO", "DEF"}, true},
		{"two hops to ACT", "INQ", "ACT", []string{"TENT", "ACT"}, true},
		{"case does not matter", "inq", "def", []string{"PRO", "DEF"}, true},
		{"no way out of an end", "ACT", "DEF", nil, false},
		{"unknown target", "INQ", "XXX", nil, false},
	}
	for _, c := range cases {
		got, ok := StatusPath(flow, c.from, c.to)
		if ok != c.ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: StatusPath(%s, %s) = %v, %v; want %v, %v", c.name, c.from, c.to, got, ok, c.want, c.ok)
		}
	}
	// A cycle in the flow ends: the search keeps the statuses it has seen.
	cyc := map[string][]string{"A": {"B"}, "B": {"A"}}
	if _, ok := StatusPath(cyc, "A", "Z"); ok {
		t.Error("a way found in a cycle")
	}
}

func TestBlockStatusHops(t *testing.T) {
	c := BlockStatusChange{From: "INQ", To: "DEF", ReservationType: "DBLK", Via: []BlockStatusHop{{To: "TEN", ReservationType: "TBLK"}}}
	got := c.Hops()
	want := []BlockStatusHop{{"TEN", "TBLK"}, {"DEF", "DBLK"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hops %v, want %v", got, want)
	}
	if one := (BlockStatusChange{From: "INQ", To: "DEF", ReservationType: "DBLK"}).Hops(); len(one) != 1 || one[0].To != "DEF" {
		t.Errorf("one hop %v", one)
	}
}

// flowOptions are block options on the golden catalogue with a block status flow in which INQ does not lead to
// DEF (the hotel of docs/Blocksmapping): INQ -> TEN -> DEF -> ACT.
func flowOptions(t *testing.T, statuses string) BlockOptions {
	t.Helper()
	opt := withCatalogueLists(t, goldenOptions(t), map[string]string{catalogue.ListBlockStatuses: statuses})
	return BlockOptions{Resolver: opt.Resolver, HotelID: "AJM"}
}

const flowStatuses = `{"items": [
	{"code": "ACT", "description": "", "next": []},
	{"code": "DEF", "description": "", "next": ["ACT"]},
	{"code": "INQ", "description": "", "next": ["TEN"]},
	{"code": "TEN", "description": "", "next": ["DEF"]}
], "list": "blockStatuses", "source": "cloud"}`

func TestBlockStatusPathThroughFlow(t *testing.T) {
	b, ps := Block(minimalBlock(), flowOptions(t, flowStatuses))
	if len(ps) > 0 {
		t.Fatalf("problems: %+v", ps)
	}
	n := b.Next
	if n == nil || n.From != "INQ" || n.To != "DEF" || n.ReservationType != "DBLK" ||
		!reflect.DeepEqual(n.Via, []BlockStatusHop{{To: "TEN", ReservationType: "TBLK"}}) {
		t.Fatalf("status change %+v", n)
	}
}

func TestBlockStatusNoWay(t *testing.T) {
	// ACT leads nowhere: a DEF block cannot be reached from the start status of this flow.
	flow := strings.Replace(flowStatuses, `"next": ["TEN"]`, `"next": []`, 1)
	flow = strings.Replace(flow, `"code": "INQ", "description": "", "next": []`, `"code": "INQ", "description": "", "next": ["ACT"]`, 1)
	_, ps := Block(minimalBlock(), flowOptions(t, flow))
	if !strings.Contains(problemText(ps), "no way from status INQ to DEF") {
		t.Errorf("problems: %+v", ps)
	}
}

func TestBlockStatusWithoutFlowIsOneHop(t *testing.T) {
	b, ps := Block(minimalBlock(), blockOptions(t))
	if len(ps) > 0 || b.Next == nil || len(b.Next.Via) != 0 {
		t.Errorf("status change %+v, problems %+v", b.Next, ps)
	}
}

func TestBlockUpdateStatusPath(t *testing.T) {
	b, ps := Block(minimalBlock(), flowOptions(t, flowStatuses))
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	c := cloudDEF("2026-06-13", "2026-06-15")
	c.Status = "INQ"
	plan, _ := BlockUpdate(b, c, "1", "H", "")
	if plan.Status == nil || len(plan.Status.Via) != 1 || plan.Status.Via[0].To != "TEN" {
		t.Fatalf("status %+v", plan.Status)
	}
	// A block already past the first hop only needs the rest.
	c.Status = "TEN"
	plan, _ = BlockUpdate(b, c, "1", "H", "")
	if plan.Status == nil || len(plan.Status.Via) != 0 || plan.Status.From != "TEN" || plan.Status.To != "DEF" {
		t.Errorf("status from TEN %+v", plan.Status)
	}
	// A block in a status from which the flow has no way is an error, not a post.
	c.Status = "ACT"
	plan, ps = BlockUpdate(b, c, "1", "H", "")
	if plan.Status != nil || !strings.Contains(problemText(ps), "no way from status ACT to DEF") {
		t.Errorf("status %+v, problems %+v", plan.Status, ps)
	}
}
