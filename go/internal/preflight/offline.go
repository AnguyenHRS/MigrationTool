// Package preflight holds the checks `validate` runs before anything is posted: offline
// (the files, the mappings and the catalogue snapshot) and online (blocks and availability
// in the cloud, read only). It only reports; it never changes the cloud or the job store.
package preflight

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/progress"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Issue is one finding, in the same shape as the problems of `post --dry-run`.
type Issue = orchestrator.Issue

// Options are the transformer options. Reservation.HasToken should always be set: validate
// reports every card that has no token, also when there is no token file.
type Options struct {
	Profile     transform.ProfileOptions
	Reservation transform.ReservationOptions
	Block       transform.BlockOptions
	Package     transform.PackageOptions
	Rate        transform.RateOptions
	Restriction transform.RestrictionOptions
	// Store (read-only, may be nil) tells which share partners are in OPERA Cloud (phase 21b).
	Store *store.Store
	// Workers bounds the online check's parallel cloud lookups (the setting workers, as the
	// post); below 1 they run one at a time.
	Workers int
}

// exportCutLength: the OXI export seems to cut names at 30 characters (decisions.md,
// 2026-10-08), so a name of exactly that length may be incomplete.
const exportCutLength = 30

// Offline validates every file: parse errors, elements the tool does not read, all transform
// problems and the name checks. Unlike a dry run it transforms every reservation, also those
// that would wait for a profile, so all their problems show up at once.
func Offline(files []string, opt Options) []Issue {
	out, _ := OfflineFiles(context.Background(), files, opt)
	return out
}

// OfflineFiles is Offline with the facts FileOutcomes needs to sort the files. Each file read
// is reported to the progress hook in ctx (phase 20w); ctx is not used otherwise.
func OfflineFiles(ctx context.Context, files []string, opt Options) ([]Issue, Facts) {
	facts := Facts{Past: map[string]bool{}}
	var out []Issue
	add := func(i Issue) { out = append(out, i) }

	type profileSource struct {
		v5, file string
		p        *oxi.Profile
	}
	var profiles []profileSource
	var profileFiles []orchestrator.ProfileFile
	var blockFiles []orchestrator.BlockFile
	var reservations []struct {
		file string
		r    *oxi.Reservation
	}
	known := map[string]string{} // V5 profile ID -> file of the copy that is used
	var blocks []struct {
		file string
		b    *oxi.Block
	}
	var stays []struct {
		file string
		s    *oxi.Stay
	}
	var rates []oxi.RateFile
	var packages []oxi.PackageFile
	var restrictions []oxi.RavrFile

	for i, f := range files {
		// Stop in the app cancels the context: the caller checks ctx.Err() and shows no result.
		if ctx.Err() != nil {
			break
		}
		if !oxi.Preloaded(ctx) { // else WithParsed reported the files as it read them
			progress.Report(ctx, progress.Files, i+1, len(files))
		}
		f = filepath.ToSlash(f) // the same report on every OS (cross-implementation diffs)
		parsed, err := oxi.ParseFileCtx(ctx, f)
		if err != nil {
			add(Issue{Entity: "file", File: f, Problem: err.Error(), Severity: transform.SeverityError})
			continue
		}
		entity, id := store.EntityProfile, ""
		switch parsed.Kind {
		case oxi.KindProfile:
			id = strings.TrimSpace(parsed.Profile.ResortProfileID)
			if id == "" {
				add(Issue{Entity: entity, File: f, Field: "mfResortProfileID", Problem: "profile has no V5 ID", Severity: transform.SeverityError})
			} else {
				profileFiles = append(profileFiles, orchestrator.ProfileFile{Path: f, Profile: parsed.Profile})
			}
		case oxi.KindReservation:
			entity, id = store.EntityReservation, strings.TrimSpace(parsed.Reservation.ReservationID)
			reservations = append(reservations, struct {
				file string
				r    *oxi.Reservation
			}{f, parsed.Reservation})
		case oxi.KindStay:
			entity, id = store.EntityStay, transform.StayID(parsed.Stay)
			stays = append(stays, struct {
				file string
				s    *oxi.Stay
			}{f, parsed.Stay})
		case oxi.KindRate:
			entity, id = store.EntityRate, transform.RateCode(parsed.Rate)
			rates = append(rates, oxi.RateFile{Path: f, Rate: parsed.Rate})
		case oxi.KindPackage:
			entity, id = store.EntityPackage, transform.PackageCode(parsed.Package)
			if id == "" {
				add(Issue{Entity: entity, File: f, Field: "packageCode", Problem: "package has no code", Severity: transform.SeverityError})
			} else {
				packages = append(packages, oxi.PackageFile{Path: f, Package: parsed.Package})
			}
		case oxi.KindBlock:
			entity, id = store.EntityBlock, transform.BlockCode(parsed.Block)
			blockFiles = append(blockFiles, orchestrator.BlockFile{Path: f, Block: parsed.Block})
		case oxi.KindRestriction:
			entity, id = store.EntityRestriction, strconv.FormatInt(parsed.Restriction.Label, 10)
			restrictions = append(restrictions, oxi.RavrFile{Path: f, Ravr: parsed.Restriction, Unknown: parsed.Unknown})
		}
		if parsed.Windows1252 {
			add(Issue{Entity: entity, File: f, SrcID: id, Severity: transform.SeverityWarning,
				Problem: "file is not UTF-8: read as Windows-1252; check special characters in OPERA Cloud"})
		}
		for _, path := range parsed.Unknown {
			add(Issue{Entity: entity, File: f, SrcID: id, Field: path, Severity: transform.SeverityWarning,
				Problem: "not read by the tool: this data is not migrated"})
		}
	}
	// One file per profile and per block, the newest message, as the post takes it (phase 59a);
	// the older ones are only warned about and go to Ignore (user, 2026-12-06).
	{
		kept, issues := orchestrator.SelectProfiles(profileFiles)
		out = append(out, issues...)
		for _, k := range kept {
			known[strings.TrimSpace(k.Profile.ResortProfileID)] = k.Path
			profiles = append(profiles, profileSource{strings.TrimSpace(k.Profile.ResortProfileID), k.Path, k.Profile})
			facts.addOlder(k.Superseded)
		}
		keptBlocks, blockIssues := orchestrator.SelectBlocks(blockFiles)
		out = append(out, blockIssues...)
		for _, k := range keptBlocks {
			blocks = append(blocks, struct {
				file string
				b    *oxi.Block
			}{k.Path, k.Block})
			facts.addOlder(k.Superseded)
		}
	}
	// One message per reservation, as the post takes it (phase 18e); the older ones go to Ignore
	// whatever the newest's outcome (phase 59i).
	{
		in := make([]orchestrator.ReservationFile, len(reservations))
		for i, r := range reservations {
			in[i] = orchestrator.ReservationFile{Path: r.file, Reservation: r.r}
		}
		kept, issues, older := orchestrator.SelectReservations(in, opt.Reservation.SharerOwnPMSID)
		out = append(out, issues...)
		facts.addOlder(older)
		if opt.Reservation.CancellationSync {
			// A cancellation older than an active message of the reservation is not sent (V5
			// reinstated it, phase 59f): not checked, Ignore, as the post leaves it.
			reinstated := map[string]bool{}
			for _, i := range orchestrator.ReinstatedCancels(in, opt.Reservation) {
				out = append(out, i)
				reinstated[i.File] = true
				facts.addOlder([]string{i.File})
			}
			kept = slices.DeleteFunc(kept, func(k orchestrator.ReservationFile) bool { return reinstated[k.Path] })
		}
		// Joining share legs that wait for their main leg (phase 21b).
		out = append(out, orchestrator.ShareWaits(ctx, in, opt.Reservation, opt.Store)...)
		reservations = reservations[:0]
		for _, k := range kept {
			reservations = append(reservations, struct {
				file string
				r    *oxi.Reservation
			}{k.Path, k.Reservation})
		}
	}
	// A profile only embedded in reservations is created from its first copy (decisions.md,
	// 2026-10-09), so that copy is the one validated; the export copy always wins. A stay that
	// is over is not posted, so its copies are not used (as in the post).
	for _, r := range reservations {
		if _, past := transform.ReservationPast(r.r, opt.Reservation); past {
			facts.Past[r.file] = true
			continue
		}
		for _, rp := range r.r.ResProfiles {
			if rp.Profile == nil {
				continue
			}
			v5 := strings.TrimSpace(rp.Profile.ResortProfileID)
			if _, ok := known[v5]; v5 == "" || ok {
				continue // no ID: the reservation transform reports it
			}
			known[v5] = r.file
			profiles = append(profiles, profileSource{v5, r.file, rp.Profile})
		}
	}
	// Block profiles the block can hold are created like embedded reservation profiles.
	for _, b := range blocks {
		for i := range b.b.Profiles {
			bp := &b.b.Profiles[i]
			v5 := strings.TrimSpace(bp.ResortProfileID)
			if _, attach := transform.BlockProfileType(bp.ProfileType); !attach {
				continue
			}
			if _, ok := known[v5]; v5 == "" || ok {
				continue
			}
			known[v5] = b.file
			profiles = append(profiles, profileSource{v5, b.file, bp})
		}
	}

	for _, s := range profiles {
		_, ps := transform.Profile(s.p, opt.Profile)
		ps = append(ps, nameProblems(s.p)...)
		out = appendProblems(out, store.EntityProfile, s.v5, s.file, ps)
	}
	{
		ps := make([]*oxi.Profile, len(profiles))
		for i, s := range profiles {
			ps[i] = s.p
		}
		out = append(out, preferenceGlobalIssues(ps, opt.Profile)...)
	}
	// Relationships (phase 17s) need the other profile too: one not in the export must be in
	// the cloud from an earlier run, or the relationship waits.
	for _, s := range profiles {
		links, _ := transform.ProfileRelationships(s.p, opt.Profile)
		for _, l := range links {
			if _, ok := known[l.TargetV5]; !ok {
				add(Issue{Entity: store.EntityProfile, SrcID: s.v5, File: s.file, Field: "Relationships", Code: l.TargetV5,
					Severity: transform.SeverityPending,
					Problem:  "relationship " + l.Body.Relationship.SourceRelation + ": profile " + l.TargetV5 + " is not in this export; the relationship waits until that profile is posted (or was posted by an earlier run)"})
			}
		}
	}
	ropt := opt.Reservation
	ropt.ProfileID = func(v5 string) string { return "{{profile:" + v5 + "}}" }
	for _, r := range reservations {
		_, ps := transform.Reservation(r.r, ropt)
		if _, cps, ok := transform.Cancel(r.r, ropt); ok && !facts.Past[r.file] {
			ps = append(ps, cps...) // what the cancel post-phase will need
		}
		out = appendProblems(out, store.EntityReservation, strings.TrimSpace(r.r.ReservationID), r.file, ps)
	}
	for _, b := range blocks {
		code := transform.BlockCode(b.b)
		if ps, ok := cloudBlockCancel(ctx, opt, code, b.b); ok {
			out = appendProblems(out, store.EntityBlock, code, b.file, ps)
			continue
		}
		_, ps := transform.Block(b.b, opt.Block)
		out = appendProblems(out, store.EntityBlock, code, b.file, ps)
	}
	sopt := transform.StayOptions{Resolver: ropt.Resolver, HotelID: ropt.HotelID} // profiles as placeholders
	for _, s := range stays {
		_, ps := transform.Stay(s.s, sopt)
		out = appendProblems(out, store.EntityStay, transform.StayID(s.s), s.file, ps)
	}
	// Packages: superseded versions and the transform problems. The rates of the same files may
	// use these packages: they are created before the rates.
	pkgIssues, pkgCode := orchestrator.CheckPackages(packages, opt.Package)
	out = append(out, pkgIssues...)
	facts.addPackages(packages, opt.Package)
	facts.addRates(rates)
	// Rates: superseded versions, inactive rates (Failed in the post), a missing base rate
	// (the rate waits) and the transform problems, as the post sees them.
	rateOpt := opt.Rate
	rateOpt.Package = pkgCode
	out = append(out, orchestrator.CheckRates(rates, rateOpt)...)
	// Restrictions: the files are replayed as one export, as the post does; a block
	// restriction whose block is not in the files waits unless the block is in the cloud.
	inRun := map[string]bool{}
	for _, b := range blocks {
		inRun[transform.BlockCode(b.b)] = true
	}
	out = append(out, orchestrator.CheckRestrictions(restrictions, opt.Restriction, inRun)...)
	Sort(out)
	return out, facts
}

// cloudBlockCancel gives the problems of a block cancelled, lost or refused in V5 that is in
// OPERA Cloud already (phase 59g): the update sets it to that status, so its reason must resolve;
// it is not "not migrated". ok is false for any other block (checked as a create), and without a
// store.
func cloudBlockCancel(ctx context.Context, opt Options, code string, b *oxi.Block) ([]transform.Problem, bool) {
	if opt.Store == nil || code == "" || !transform.BlockCancelled(b, opt.Block) {
		return nil, false
	}
	j, ok, err := opt.Store.Get(ctx, store.EntityBlock, code, store.StepCreate)
	if err != nil || !ok || j.Status != store.Done {
		return nil, false
	}
	c, ps := transform.BlockCancelOf(b, opt.Block)
	if c != nil && !transform.HasErrors(ps) {
		ps = append(ps, transform.Problem{Severity: transform.SeverityWarning, Field: "mfBookingStatus", Code: strings.TrimSpace(b.BookingStatus),
			Problem: "block " + j.DstID + " is in OPERA Cloud: with Update changed records = Yes the post sets it to " + c.Status + " (" + c.Type + "), unless it is " + c.Type + " there already"})
	}
	return ps, true
}

// nameProblems are the name checks that do not block posting: a name of exactly the
// export's cut length, and a name with no letter at all (OHIP rejected such given names,
// report error 9). Names are personal data, so they never go into Code.
func nameProblems(p *oxi.Profile) []transform.Problem {
	n := p.IndividualName
	if n == nil {
		return nil
	}
	var out []transform.Problem
	check := func(field, v string) {
		v = strings.TrimSpace(v)
		switch {
		case v == "":
		case !strings.ContainsFunc(v, unicode.IsLetter):
			out = append(out, transform.Problem{Field: field, Severity: transform.SeverityWarning, Problem: "name has no letters"})
		case utf8.RuneCountInString(v) == exportCutLength:
			out = append(out, transform.Problem{Field: field, Severity: transform.SeverityWarning,
				Problem: "name is exactly 30 characters: the V5 export may have cut it; check it in V5"})
		}
	}
	check("IndividualName/nameSur", n.NameSur)
	if transform.IndividualProfile(p.ProfileType) {
		check("IndividualName/nameFirst", n.NameFirst)
	} else {
		// Account name lines 2 and 3 are migrated too (companyName2/3).
		check("IndividualName/name2", n.Name2)
		check("IndividualName/name3", n.Name3)
	}
	return out
}

func appendProblems(out []Issue, entity, srcID, file string, ps []transform.Problem) []Issue {
	for _, p := range ps {
		out = append(out, Issue{Code: p.Code, Entity: entity, Field: p.Field, File: file,
			Problem: p.Problem, Severity: p.Severity, SrcID: srcID})
	}
	return out
}

// Sort orders issues by file, entity, record, field and text, so the report is stable.
func Sort(is []Issue) {
	slices.SortStableFunc(is, func(a, b Issue) int {
		return cmp.Or(
			cmp.Compare(a.File, b.File), cmp.Compare(a.Entity, b.Entity), cmp.Compare(a.SrcID, b.SrcID),
			cmp.Compare(a.Field, b.Field), cmp.Compare(a.Problem, b.Problem), cmp.Compare(a.Code, b.Code))
	})
}

// HasErrors reports whether any issue blocks posting.
func HasErrors(is []Issue) bool {
	return slices.ContainsFunc(is, func(i Issue) bool { return i.Severity == transform.SeverityError })
}
