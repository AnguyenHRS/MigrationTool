package resolve

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/v5extract"
)

// v5Facts reads what V5 says about a record from the export files the job store names (the
// file of the record's job); a record whose file the store does not name, or that cannot be
// read any more, is not compared (the check then rests on the cloud read and the store).
type v5Facts struct {
	st *store.Store
	ar map[string]arOwner // V5 AR number -> its profile, read once
}

type arOwner struct{ v5Profile, cloudProfile string }

// blockDates returns the V5 block's first night and end date (first night + nights, as the
// block create sends it) from the export file of the block's create job.
func (f *v5Facts) blockDates(ctx context.Context, code string) (start, end string, ok bool, err error) {
	j, found, err := f.st.Get(ctx, store.EntityBlock, code, store.StepCreate)
	if err != nil || !found || j.File == "" {
		return "", "", false, err
	}
	x, perr := oxi.ParseFile(j.File)
	if perr != nil || x.Block == nil || x.Block.TimeSpan == nil {
		return "", "", false, nil
	}
	ts := x.Block.TimeSpan
	s := strings.TrimSpace(ts.StartTime)
	if len(s) > 10 {
		s = s[:10]
	}
	first, err1 := time.Parse(time.DateOnly, s)
	nights, err2 := strconv.Atoi(strings.TrimSpace(ts.NumberOfTimeUnits))
	if err1 != nil || err2 != nil || nights < 1 {
		return "", "", false, nil
	}
	return first.Format(time.DateOnly), first.AddDate(0, 0, nights).Format(time.DateOnly), true, nil
}

// arProfile returns the V5 profile that carries the AR number (from the files of the profiles'
// AR account jobs) and its cloud ID; both "" when the store names no such profile or the
// profile has no cloud ID yet.
func (f *v5Facts) arProfile(ctx context.Context, no string) (v5Profile, cloudProfile string, err error) {
	if f.ar == nil {
		f.ar = map[string]arOwner{}
		jobs, err := f.st.Jobs(ctx, time.Time{}, time.Time{})
		if err != nil {
			return "", "", err
		}
		for _, j := range jobs {
			if j.Entity != store.EntityProfile || j.Step != store.StepARAccount || j.File == "" {
				continue
			}
			x, perr := oxi.ParseFile(j.File)
			if perr != nil || x.Profile == nil {
				continue
			}
			n := transform.ARNumber(x.Profile)
			if n == "" {
				continue
			}
			cloud, _, err := f.st.DstID(ctx, store.EntityProfile, j.SrcID)
			if err != nil {
				return "", "", err
			}
			f.ar[n] = arOwner{v5Profile: j.SrcID, cloudProfile: cloud}
		}
	}
	o := f.ar[no]
	return o.v5Profile, o.cloudProfile, nil
}

// Template writes a kind's CSV with the V5 column filled for the records that need attention
// (their create job is in the job store and not done) and the OPERA Cloud column empty.
// Reservations are listed by the V5 confirmation number of the extract; without the extract
// only the header is written. AR accounts come from the profiles' open AR account steps.
func Template(ctx context.Context, w io.Writer, k Kind, extract []v5extract.Reservation, st *store.Store) (int, error) {
	if _, ok := columns[k]; !ok {
		return 0, fmt.Errorf("unknown kind %q", k)
	}
	var values []string
	if st != nil {
		jobs, err := st.Jobs(ctx, time.Time{}, time.Time{})
		if err != nil {
			return 0, err
		}
		open := map[string]store.Job{}
		for _, j := range jobs {
			if j.Status == store.Done {
				continue
			}
			switch {
			case k == KindReservation && j.Entity == store.EntityReservation && j.Step == store.StepCreate,
				k == KindBlock && j.Entity == store.EntityBlock && j.Step == store.StepCreate:
				open[j.SrcID] = j
			case k == KindAR && j.Entity == store.EntityProfile && j.Step == store.StepARAccount:
				if x, err := oxi.ParseFile(j.File); err == nil && x.Profile != nil {
					if n := transform.ARNumber(x.Profile); n != "" {
						if _, _, done, _ := st.ResolvedAR(ctx, n); !done {
							values = append(values, n)
						}
					}
				}
			}
		}
		switch k {
		case KindReservation:
			for _, x := range extract {
				if _, ok := open[x.ID]; ok && strings.TrimSpace(x.Confirmation) != "" {
					values = append(values, strings.TrimSpace(x.Confirmation))
				}
			}
		case KindBlock:
			for code := range open {
				values = append(values, code)
			}
		}
	}
	sort.Strings(values)
	values = slices.Compact(values)
	cw := csv.NewWriter(w)
	if err := cw.Write(Columns(k)); err != nil {
		return 0, err
	}
	for _, v := range values {
		if err := cw.Write([]string{v, ""}); err != nil {
			return 0, err
		}
	}
	cw.Flush()
	return len(values), cw.Error()
}
