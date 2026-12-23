package orchestrator

import (
	"context"
	"slices"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// reopenedClosings warns for closings posted earlier that V5 has opened or cleared again (phase
// 62f, R-11). The tool never removes a restriction (decisions.md 2026-10-25: the hotel's own
// closings must survive), so without a word the rate or block stays closed in OPERA Cloud. The
// job store says what was posted; OPERA Cloud is read, and only nights it still holds closed are
// named, so the warning ends when the hotel removes the restriction. Dates the current export
// closes again are left out.
func reopenedClosings(ctx context.Context, openings []transform.RestrictionOpening, current []restrictionItem, opt PostOptions) []Issue {
	if len(openings) == 0 {
		return nil
	}
	jobs, err := opt.Store.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return []Issue{{Entity: store.EntityRestriction, Severity: transform.SeverityWarning, Problem: "reopened restrictions not checked: " + err.Error()}}
	}
	var closing []closingKey // what the export closes now
	for _, it := range current {
		if k, ok := parseClosingKey(it.key); ok {
			closing = append(closing, k)
		}
	}
	var out []Issue
	for _, j := range jobs {
		k, ok := parseClosingKey(j.SrcID)
		if j.Entity != store.EntityRestriction || j.Step != store.StepCreate || j.Status != store.Done || !ok {
			continue
		}
		var nights []string
		var file string
		for d := k.start; d <= k.end && d != ""; d = nextDay(d) {
			if d < opt.Restriction.BusinessDate || slices.ContainsFunc(closing, func(c closingKey) bool { return c.holds(k, d) }) {
				continue
			}
			for _, o := range openings {
				if o.Block == k.block && o.Rate == k.rate && (o.Code == "" || strings.EqualFold(o.Code, k.code)) && slices.Contains(o.Dates, d) {
					nights, file = append(nights, d), o.File
					break
				}
			}
		}
		if len(nights) == 0 {
			continue
		}
		out = append(out, stillClosed(ctx, k, j.SrcID, file, nights, opt)...)
	}
	return out
}

// stillClosed reads OPERA Cloud and reports the nights of the reopened closing it still holds.
func stillClosed(ctx context.Context, k closingKey, key, file string, nights []string, opt PostOptions) []Issue {
	ctx = store.WithJob(ctx, store.EntityRestriction, key, store.StepCreate)
	p := &restrictionPoster{opt: opt, it: restrictionItem{key: key, block: k.block, files: []string{file}}}
	var blockID, what string
	switch {
	case k.block != "":
		id, found, _ := p.block(ctx)
		if !found {
			return p.issues // the block is gone, or the lookup failed (reported)
		}
		blockID, what = id, "block "+k.block
	case k.rate != "":
		what = "rate " + k.rate
	default:
		what = "the hotel"
	}
	var hits []ohip.RestrictionHit
	var err error
	if blockID != "" {
		hits, err = opt.Cloud.GetBlockRestrictions(ctx, blockID, nights[0], nights[len(nights)-1])
	} else {
		hits, err = opt.Cloud.GetRestrictions(ctx, nights[0], nights[len(nights)-1], k.rate)
	}
	if err != nil {
		p.issue(transform.SeverityWarning, "", k.code, what+": reopened in V5, OPERA Cloud not checked: "+store.Scrub(err.Error()))
		return p.issues
	}
	var held []string
	for _, d := range nights {
		day, err := time.Parse(time.DateOnly, d)
		if err != nil {
			continue
		}
		var days [7]bool // Monday first
		days[(int(day.Weekday())+6)%7] = true
		if slices.ContainsFunc(mergeSpans(hits), func(h ohip.RestrictionHit) bool {
			return (blockID != "" || k.rate != "" || h.House) && covers(h, k.code, k.rate, d, d, days)
		}) {
			held = append(held, d)
		}
	}
	if len(held) > 0 {
		p.issue(transform.SeverityWarning, "", k.code, what+": reopened in V5, but OPERA Cloud still holds "+k.code+" on "+strings.Join(held, ", ")+
			" from an earlier post; the tool does not clear restrictions: remove it in OPERA Cloud")
	}
	return p.issues
}

// closingKey is a restriction job's key read back (see restrictionItems).
type closingKey struct{ block, rate, code, start, end string }

func parseClosingKey(key string) (closingKey, bool) {
	parts := strings.Split(key, "|")
	var k closingKey
	switch {
	case len(parts) == 4 && parts[0] == "hotel":
		k.rate, k.code = parts[1], parts[2]
	case len(parts) == 3 && strings.HasPrefix(parts[0], "block:"):
		k.block, k.code = strings.TrimPrefix(parts[0], "block:"), parts[1]
	default:
		return k, false
	}
	var ok bool
	k.start, k.end, ok = strings.Cut(parts[len(parts)-1], "..")
	return k, ok
}

// holds reports whether c closes night d of the same scope and code as k.
func (c closingKey) holds(k closingKey, d string) bool {
	return c.block == k.block && c.rate == k.rate && c.code == k.code && c.start <= d && d <= c.end
}
