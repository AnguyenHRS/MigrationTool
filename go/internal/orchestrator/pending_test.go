package orchestrator

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// TestPendingSeverity (phase 23a): every waiting message of the list signed off by the user
// (2026-11-13) comes out as severity pending, its text unchanged, on the fake cloud; the block
// grid that waits for house rooms too. One case per message.
func TestPendingSeverity(t *testing.T) {
	ctx := context.Background()
	newStore := func(t *testing.T) *store.Store { return openStore(t, filepath.Join(t.TempDir(), "store.db")) }
	profilesUnknown := func(c *fakeCloud) {
		c.createErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), false }
	}
	post := func(t *testing.T, files []string, o PostOptions) []Issue {
		t.Helper()
		res, err := Post(ctx, files, o)
		if err != nil {
			t.Fatal(err)
		}
		return res.Problems
	}
	plan := func(t *testing.T, files []string, o Options) []Issue {
		t.Helper()
		p, err := BuildPlan(ctx, files, o)
		if err != nil {
			t.Fatal(err)
		}
		return p.Problems
	}

	cases := []struct {
		name    string
		problem string // part of the message, as it is written today
		run     func(t *testing.T) []Issue
	}{
		{"block link waits for the reservation", "block link waits until the reservation is posted", func(t *testing.T) []Issue {
			// A link job left waiting for the block, of a reservation that is not in the cloud.
			st := newStore(t)
			j, _ := st.Enqueue(ctx, store.EntityReservation, "30081651", store.StepBlockLink, "r.xml", "TST130626X|h")
			st.Wait(ctx, j, []string{"block:TST130626X"})
			return post(t, blockFiles(t, true)[:1], postOptions(t, st, newFakeCloud()))
		}},
		{"block not in the cloud yet", "is not in the cloud yet: reservation", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			cloud.blockErr = func(int) (error, bool) {
				return &ohip.HTTPError{Op: "postBlock", Status: 400, Detail: "Invalid block status"}, false
			}
			return post(t, blockFiles(t, true), postOptions(t, newStore(t), cloud))
		}},
		{"dry run: block not in the export", "is not in the cloud nor in this export: the reservation is posted without it", func(t *testing.T) []Issue {
			o := postOptions(t, nil, nil)
			return plan(t, blockFiles(t, true)[1:], Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
		}},
		{"share waits for both legs", "waits until both legs are posted", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			cloud.resErr = func(n int) (error, bool) {
				if n == 2 {
					return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "rate code invalid"}, false
				}
				return nil, false
			}
			o := shareOptions(t, newStore(t), cloud)
			o.Workers = 1
			return post(t, shareFiles(t, "30081651", "30081652"), o)
		}},
		{"joining leg waits for its main leg", "waits for its main leg " + batchMain, func(t *testing.T) []Issue {
			st := newStore(t)
			_, join := batchShareFiles(t)
			return post(t, []string{join}, batchOptions(t, st, newFakeCloud()))
		}},
		{"validate: joining leg waits for its main leg", "waits for its main leg " + batchMain, func(t *testing.T) []Issue {
			st := newStore(t)
			o := batchOptions(t, st, newFakeCloud())
			_, join := batchShareFiles(t)
			parsed, err := oxi.ParseFile(join)
			if err != nil {
				t.Fatal(err)
			}
			return ShareWaits(ctx, []ReservationFile{{Path: join, Reservation: parsed.Reservation}}, o.Reservation, st)
		}},
		{"check-in waits for the reservation", "check-in waits until the reservation is posted", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			profilesUnknown(cloud)
			o := checkInOptions(t, newStore(t), cloud, "2026-06-13")
			o.VerifyDelays = nil
			return post(t, inHouseFile(t, "1209"), o)
		}},
		{"check-in waits for the update", "check-in waits until the reservation update is done", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			st := newStore(t)
			files := copyReservations(t, "30081651")
			changeFile(t, files[0], "</RoomStay>", "<roomID>1209</roomID></RoomStay>")
			post(t, files, checkInOptions(t, st, cloud, "2026-06-13"))
			changeFile(t, files[0], `reservationStatusType="RESERVED"`, `reservationStatusType="INHOUSE"`)
			changeFile(t, files[0], "</ResComments>", "<ResComment><comment>Arrived early</comment><mfcommentType>RESERVATION</mfcommentType></ResComment></ResComments>")
			o := checkInOptions(t, st, cloud, "2026-06-13")
			o.UpdateChanged = true
			cloud.linkDrop = true
			return post(t, files, o)
		}},
		{"check-in on another date", "is not the business date 2026-06-12: not checked in", func(t *testing.T) []Issue {
			return post(t, inHouseFile(t, "1209"), checkInOptions(t, newStore(t), newFakeCloud(), "2026-06-12"))
		}},
		{"cancel waits for the reservation", "cancel waits until the reservation is posted", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			profilesUnknown(cloud)
			st := newStore(t)
			o := cancelOptions(t, st, cloud)
			o.VerifyDelays = nil
			post(t, copyReservations(t, cancelledRID), o)
			return post(t, []string{cancelled(t, t.TempDir(), cancelledRID+".xml", "03")}, o)
		}},
		{"room routing waits for this reservation", "routing to another reservation waits until this reservation is posted", func(t *testing.T) []Issue {
			// The routing reservation's create waits (its profiles are not in the cloud) while
			// a room routing job of it is open.
			st := newStore(t)
			j, _ := st.Enqueue(ctx, store.EntityReservation, "30081651", store.StepRoomRouting, "r.xml", "h")
			st.Wait(ctx, j, []string{"reservation:29525401"})
			cloud := newFakeCloud()
			profilesUnknown(cloud)
			o := postOptions(t, st, cloud)
			o.VerifyDelays = nil
			return post(t, withRoomRouting(t)[:1], o)
		}},
		{"room routing waits for its target", "waits until it is posted (it must be in this or a later export)", func(t *testing.T) []Issue {
			return post(t, withRoomRouting(t)[:1], postOptions(t, newStore(t), newFakeCloud()))
		}},
		{"routing and fixed charges wait for the update", "routing and fixed charges wait until the reservation update is done", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			st := newStore(t)
			files := withFixedCharge(t)
			post(t, files, postOptions(t, st, cloud))
			changeFile(t, files[0], "<valueNum>548.88</valueNum>", "<valueNum>600.00</valueNum>")
			o := postOptions(t, st, cloud)
			o.UpdateChanged = true
			cloud.linkDrop = true
			return post(t, files, o)
		}},
		{"reservation waits for profiles", "waits for profile(s) without a cloud ID", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			profilesUnknown(cloud)
			o := postOptions(t, newStore(t), cloud)
			o.VerifyDelays = nil
			return post(t, copyReservations(t, "29525401"), o)
		}},
		{"block waits for profiles", "waits for profile(s) without a cloud ID", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			profilesUnknown(cloud)
			o := postOptions(t, newStore(t), cloud)
			o.VerifyDelays = nil
			return onlyEntity(post(t, blockFiles(t, false), o), store.EntityBlock)
		}},
		{"stay waits for profiles", "waits for profile(s) without a cloud ID: 1091756, 1262701", func(t *testing.T) []Issue {
			return post(t, stayFile(t), stayPostOptions(t, newStore(t), newFakeCloud()))
		}},
		{"inventory item not available", "the reservation waits", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			cloud.items = map[string]map[string]int{"BBC": {"2026-05-31": 1, "2026-06-01": 0}}
			return post(t, copyReservations(t, "30241901"), postOptions(t, newStore(t), cloud))
		}},
		{"relationship waits for the other profile", "waits for profile", func(t *testing.T) []Issue {
			dir := t.TempDir()
			st := openStore(t, filepath.Join(dir, "store.db"))
			return onlyField(post(t, relFiles(t, dir, false), relPostOptions(t, st, newFakeCloud())), "Relationships")
		}},
		{"dry run: relationship waits for the other profile", "waits for profile 14698: not in this export and not posted yet", func(t *testing.T) []Issue {
			dir := t.TempDir()
			files := []string{filepath.Join(dir, "master.xml")}
			writeTestFile(t, files[0], relProfile("CORPORATE", "24478", "Example Holding", "C-MASTER", "CORPORATE", "14698"))
			return plan(t, files, withRelationshipPairs(t, options(t, 2, nil)))
		}},
		{"rate waits for its base rate", "waits for rate:DAILY", func(t *testing.T) []Issue {
			return post(t, rateSamples(t), ratePostOptions(t, newStore(t), newFakeCloud(), false))
		}},
		{"validate: rate waits for its base rate", "base rate DAILY is not in the cloud nor in these files: the rate waits for it", func(t *testing.T) []Issue {
			var files []oxi.RateFile
			for _, path := range rateSamples(t) {
				f, err := oxi.ParseFile(path)
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, oxi.RateFile{Path: path, Rate: f.Rate})
			}
			return CheckRates(files, transform.RateOptions{Resolver: rateResolver(t, false), HotelID: "KIBKK1"})
		}},
		{"restriction waits for its block", "block not found in the cloud nor in the job store: the restriction waits for it", func(t *testing.T) []Issue {
			cloud := &fakeCloud{blocks: map[string]string{}}
			return post(t, ravrFiles(t, ravrClosed), restrictionPostOptions(t, openStore(t, filepath.Join(t.TempDir(), "jobs.db")), cloud))
		}},
		{"validate: restriction waits for its block", RestrictionBlockWaits, func(t *testing.T) []Issue {
			return CheckRestrictions(collectRestrictions(context.Background(), ravrFiles(t, ravrClosed)), restrictionOpts(t, nil).Restriction, nil)
		}},
		{"block grid waits for house rooms", "the house lacks rooms for the grid", func(t *testing.T) []Issue {
			cloud := newFakeCloud()
			cloud.free = map[string]int{"SUAK": 2}
			return post(t, blockFiles(t, true), postOptions(t, newStore(t), cloud))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			is := tc.run(t)
			n := 0
			for _, i := range is {
				if !strings.Contains(i.Problem, tc.problem) {
					continue
				}
				n++
				if i.Severity != transform.SeverityPending {
					t.Errorf("%q: severity %s", i.Problem, i.Severity)
				}
			}
			if n == 0 {
				t.Errorf("no problem %q in %v", tc.problem, is)
			}
		})
	}
}

func onlyEntity(is []Issue, entity string) []Issue {
	var out []Issue
	for _, i := range is {
		if i.Entity == entity {
			out = append(out, i)
		}
	}
	return out
}

func onlyField(is []Issue, field string) []Issue {
	var out []Issue
	for _, i := range is {
		if i.Field == field {
			out = append(out, i)
		}
	}
	return out
}
