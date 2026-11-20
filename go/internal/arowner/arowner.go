// Package arowner finds the migrated profile that carries a V5 AR account number. The job store
// keeps no AR numbers: they are read again from the export files of the profiles' create jobs (a
// profile file, or the reservation or block file a profile was created from), wherever the app
// has moved those files since. Used by `resolve` (phase 23c) and the Update OPERA Cloud action
// Create AR accounts (phase 22d), which runs when the profile post created no AR accounts.
package arowner

import (
	"context"
	"strings"
	"time"

	"oxi2ohip/internal/exportfile"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Owner is a migrated profile carrying an AR number.
type Owner struct {
	V5Profile    string // V5 profile ID (the job's SrcID)
	CloudProfile string // cloud profile ID; "" while the profile is not created yet
	File         string // the export file it was read from, as the job store names it
}

// Index maps each V5 AR number to the profiles carrying it (more than one is the hotel's to
// sort out). Unread or missing files are skipped: Unread counts them.
type Index struct {
	Owners map[string][]Owner
	Unread int
}

// Build reads the profile create jobs of the store (done or not) and the AR account steps, one
// file read per path.
func Build(ctx context.Context, st *store.Store) (Index, error) {
	ix := Index{Owners: map[string][]Owner{}}
	if st == nil {
		return ix, nil
	}
	jobs, err := st.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return ix, err
	}
	type src struct{ file, cloud string }
	profiles := map[string]src{} // V5 profile ID -> its file and cloud ID
	var order []string
	for _, j := range jobs {
		if j.Entity != store.EntityProfile || j.File == "" || (j.Step != store.StepCreate && j.Step != store.StepARAccount) {
			continue
		}
		s, seen := profiles[j.SrcID]
		if !seen {
			order = append(order, j.SrcID)
		}
		if s.file == "" {
			s.file = j.File
		}
		if j.Step == store.StepCreate {
			s.file = j.File // the create's file is the one the profile came from
			if j.Status == store.Done {
				s.cloud = j.DstID
			}
		}
		profiles[j.SrcID] = s
	}
	parsed := map[string]*oxi.File{}
	for _, v5 := range order {
		if err := ctx.Err(); err != nil {
			return ix, err
		}
		s := profiles[v5]
		x, ok := parsed[s.file]
		if !ok {
			if now, _ := exportfile.Find(s.file); now != "" {
				x, _ = oxi.ParseFile(now)
			}
			parsed[s.file] = x
		}
		p := profileIn(x, v5)
		if p == nil {
			ix.Unread++
			continue
		}
		if no := transform.ARNumber(p); no != "" {
			ix.Owners[no] = append(ix.Owners[no], Owner{V5Profile: v5, CloudProfile: s.cloud, File: s.file})
		}
	}
	return ix, nil
}

// profileIn returns the V5 profile of a file: the file's own profile, or the one a reservation
// or block embeds under that V5 ID.
func profileIn(x *oxi.File, v5 string) *oxi.Profile {
	switch {
	case x == nil:
		return nil
	case x.Profile != nil:
		return x.Profile
	case x.Reservation != nil:
		for _, rp := range x.Reservation.ResProfiles {
			if rp.Profile != nil && strings.TrimSpace(rp.Profile.ResortProfileID) == v5 {
				return rp.Profile
			}
		}
	case x.Block != nil:
		for i := range x.Block.Profiles {
			if strings.TrimSpace(x.Block.Profiles[i].ResortProfileID) == v5 {
				return &x.Block.Profiles[i]
			}
		}
	}
	return nil
}
