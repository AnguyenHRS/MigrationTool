package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

var amountValue = regexp.MustCompile(`(<Amount[^>]*>\s*<valueNum>)[^<]*`)

// bothRatedFiles turns two sample reservations into a share whose legs both carry a rate, as
// V5 exports a Split or a Full share (Newsamples/Sharer_Split_Rate and Full, phase 18d): each
// RoomStay names the other in mfshareCode, no room, and each leg its own nightly amount.
func bothRatedFiles(t *testing.T, mainAmount, joinAmount string) []string {
	t.Helper()
	files := copyReservations(t, "30081651", "30081652")
	link := func(f, partner, amount string) {
		b := string(mustRead(t, f))
		b = strings.Replace(b, "</RoomStay>", "<mfshareCode>"+partner+".1</mfshareCode></RoomStay>", 1)
		b = ratePlans.ReplaceAllStringFunc(b, func(s string) string {
			return amountValue.ReplaceAllString(s, "${1}"+amount)
		})
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link(files[0], "30081652", mainAmount)
	link(files[1], "30081651", joinAmount)
	return files
}

// TestShareCombineBothRated: a share whose legs both carry a rate (V5 Split: half the rate on
// each leg; Full: the whole rate on each) is combined once onto the lower V5 ID, each leg
// created with its own amounts, a warning says OPERA Cloud shows it as Full, the read-back of
// the amounts finds them unchanged, and a re-run sends nothing.
func TestShareCombineBothRated(t *testing.T) {
	for name, amount := range map[string]string{"split": "75", "full": "150"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			cloud := newFakeCloud()
			files := bothRatedFiles(t, amount, amount)
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			res, err := Post(ctx, files, shareOptions(t, st, cloud))
			if err != nil {
				t.Fatal(err)
			}
			mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
			joinCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081652")
			if res.Reservations.Created != 2 || *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 {
				t.Fatalf("%+v shares %+v, %d posts; %v", res.Reservations, res.Shares, cloud.sharePosts, errorsOf(res.Problems))
			}
			want := mainCloud + ` {"criteria":{"combineShareInstruction":{"distributionType":"Entire"},"existingReservationId":{"id":"` + joinCloud + `","type":"Reservation"},"hotelId":"AJM"}}`
			if cloud.shareBodies[0] != want {
				t.Errorf("combine call\n got %s\nwant %s", cloud.shareBodies[0], want)
			}
			for _, id := range []string{mainCloud, joinCloud} {
				c := cloud.cloudRes(t, id)
				if len(c.Nights) == 0 {
					t.Fatalf("reservation %s has no nights", id)
				}
				for d, n := range c.Nights {
					if n.Amount != mustFloat(t, amount) {
						t.Errorf("reservation %s night %s amount %v, want %s", id, d, n.Amount, amount)
					}
				}
			}
			if !hasProblem(res.Problems, "both share legs carry a rate") || hasProblem(res.Problems, "other amounts than V5") ||
				hasProblem(res.Problems, "not combined") {
				t.Errorf("problems %v", res.Problems)
			}
			// Phase 18a: both legs carry the rate amount in the legacy columns.
			for id, f := range legacyShareFlags(t, st) {
				if !strings.HasPrefix(f, "111 ") {
					t.Errorf("legacy share flags of %s: %s", id, f)
				}
			}

			reads := cloud.resReads
			again, _ := Post(ctx, files, shareOptions(t, st, cloud))
			if *again.Shares != (ShareCounts{Existing: 1}) || cloud.sharePosts != 1 || cloud.resReads != reads {
				t.Errorf("re-run %+v, %d posts, %d new reservation reads", again.Shares, cloud.sharePosts, cloud.resReads-reads)
			}
		})
	}
}

func mustFloat(t *testing.T, s string) float64 {
	t.Helper()
	var f float64
	if err := json.Unmarshal([]byte(s), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// respreadCloud halves the joining leg's amounts when the share is combined, as OPERA would if
// it spread the rate over the legs.
type respreadCloud struct{ *fakeCloud }

func (c respreadCloud) CombineShares(ctx context.Context, mainID string, body []byte) error {
	if err := c.fakeCloud.CombineShares(ctx, mainID, body); err != nil {
		return err
	}
	var b transform.CombineShareRequest
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	id := b.Criteria.ExistingReservationID.ID
	var stay map[string]any
	if err := json.Unmarshal(c.roomStays[id], &stay); err != nil {
		return err
	}
	rates, _ := stay["roomRates"].([]any)
	for _, rr := range rates {
		rate, _ := rr.(map[string]any)["rates"].(map[string]any)["rate"].([]any)
		for _, r := range rate {
			base := r.(map[string]any)["base"].(map[string]any)
			base["amountBeforeTax"] = base["amountBeforeTax"].(float64) / 2
		}
	}
	raw, err := json.Marshal(stay)
	c.roomStays[id] = raw
	return err
}

// TestShareCombineBothRatedAmountsChanged: a leg whose amounts differ from V5 after the
// combine is a warning naming it; the share is still done.
func TestShareCombineBothRatedAmountsChanged(t *testing.T) {
	ctx := context.Background()
	fake := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(ctx, bothRatedFiles(t, "150", "150"), shareOptions(t, st, respreadCloud{fake}))
	if err != nil {
		t.Fatal(err)
	}
	joinCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081652")
	j, _, _ := st.Get(ctx, store.EntityReservation, "30081652", store.StepCombineShare)
	if *res.Shares != (ShareCounts{Created: 1}) || j.Status != store.Done {
		t.Fatalf("shares %+v, job %+v; %v", res.Shares, j, errorsOf(res.Problems))
	}
	if !hasProblem(res.Problems, "reservation "+joinCloud+" of 30081652 holds other amounts than V5") ||
		!hasProblem(res.Problems, "75 (sent 150)") {
		t.Errorf("no warning naming the joining leg: %v", res.Problems)
	}
	mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	if hasProblem(res.Problems, "reservation "+mainCloud+" of 30081651 holds") {
		t.Errorf("main leg reported: %v", res.Problems)
	}
}
