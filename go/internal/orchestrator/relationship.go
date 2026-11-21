package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// relLink is one relationship to post: the profile it is sent from and the resolved link.
type relLink struct {
	src  profileSource
	link transform.ProfileLink
}

// jobID is the relationship's job: "<source V5>><target V5>" in step relationships.
func (r relLink) jobID() string { return r.src.v5 + ">" + r.link.TargetV5 }

// pickRelationships resolves the relationships of the profiles that may send them (use) and
// keeps one per pair: V5 exports a relationship on both profiles (the contact's CONTACT and the
// company's ACCOUNT), and one post makes both sides in OPERA Cloud. The side marked primary
// sends it, else the first in file order. The other side, posted alone by a later run, finds it
// on the read before the post.
func pickRelationships(profiles []profileSource, use func(i int) bool, opt transform.ProfileOptions) []relLink {
	var out []relLink
	index := map[string]int{}
	for i, src := range profiles {
		if !use(i) {
			continue
		}
		links, _ := transform.ProfileRelationships(src.profile, opt)
		for _, l := range links {
			key := pairKey(src.v5, l)
			k, seen := index[key]
			switch {
			case !seen:
				index[key] = len(out)
				out = append(out, relLink{src: src, link: l})
			case l.Body.Relationship.Primary == "true" && out[k].link.Body.Relationship.Primary != "true":
				out[k] = relLink{src: src, link: l}
			}
		}
	}
	return out
}

// pairKey names a relationship the same from either side.
func pairKey(srcV5 string, l transform.ProfileLink) string {
	a, ca := srcV5, l.Body.Relationship.SourceRelation
	b, cb := l.TargetV5, l.Body.Relationship.TargetRelation
	if a > b {
		a, ca, b, cb = b, cb, a, ca
	}
	return a + "|" + ca + "|" + b + "|" + cb
}

// relResult is one relationship job's outcome.
type relResult struct {
	file     string
	out      outcome
	problems []Issue
}

// postRelationships posts the run's profile relationships (phase 17t), after every profile of
// the run is done. A profile that is not done sends none (its own failure is reported by its
// create); a relationship whose other profile has no cloud ID yet waits for it and is sent by a
// later run. nil counts: no profile of the run has a relationship.
func postRelationships(ctx context.Context, profiles []profileSource, hashes *fileHashes, opt PostOptions) (*ARCounts, []relResult) {
	done := make([]string, len(profiles))
	for i, src := range profiles {
		if id, ok, err := opt.Store.DstID(ctx, store.EntityProfile, src.v5); err == nil && ok {
			done[i] = id
		}
	}
	links := pickRelationships(profiles, func(i int) bool { return done[i] != "" }, opt.Profile)
	if len(links) == 0 {
		return nil, nil
	}
	results := make([]relResult, len(links))
	runPoolOnPanic(ctx, opt.Workers, len(links), func(ctx context.Context, i int) {
		l := links[i]
		p := &poster{opt: opt, src: l.src}
		results[i].out = p.relationship(ctx, l, hashes.of(l.src.file))
		results[i].file = l.src.file
		results[i].problems = p.out.problems
		opt.Log("profile %s: relationship %s with %s %s", l.src.v5, l.link.Body.Relationship.SourceRelation, l.link.TargetV5, outcomeName(results[i].out))
	}, func(i int, _ any) { results[i] = relResult{file: links[i].src.file, out: outUnfinished} })
	counts := &ARCounts{}
	for _, r := range results {
		counts.add(r.out)
	}
	return counts, results
}

// relationship makes sure one relationship is in OPERA Cloud. The source profile's links are
// read first (also the reverse side counts: OPERA keeps both); only a missing one is sent, as in
// the hotel's working request, and read back after (a 2xx alone is not proof on UAT).
func (p *poster) relationship(ctx context.Context, l relLink, hash string) outcome {
	jobID := l.jobID()
	ctx = store.WithJob(ctx, store.EntityProfile, jobID, store.StepRelationships)
	st := p.opt.Store
	const field = "Relationships"
	rel := l.link.Body.Relationship
	j, err := st.Enqueue(ctx, store.EntityProfile, jobID, store.StepRelationships, p.src.file, hash)
	if err != nil {
		p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
		return outFailed
	}
	if j.Status == store.Done {
		return outSkipped
	}
	sourceID, _, err := st.DstID(ctx, store.EntityProfile, l.src.v5)
	if err != nil {
		p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
		return outFailed
	}
	targetID, ok, err := st.DstID(ctx, store.EntityProfile, l.link.TargetV5)
	if err != nil {
		p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
		return outFailed
	}
	if !ok {
		if j.Status == store.Pending || j.Status == store.Waiting {
			if _, err := st.Wait(ctx, j, []string{l.link.TargetV5}); err != nil {
				p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
				return outFailed
			}
		}
		p.issue(transform.SeverityPending, field, l.link.TargetV5, "relationship "+rel.SourceRelation+" waits for profile "+l.link.TargetV5+": not in OPERA Cloud yet")
		return outWaiting
	}
	if j.Status == store.Waiting {
		if j, err = st.Release(ctx, j); err != nil {
			p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
			return outFailed
		}
	}
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
		return outFailed
	}
	unknown := func(cause string) outcome {
		cause = store.Scrub(cause)
		p.issue(transform.SeverityError, field, l.link.TargetV5, cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
		}
		return outUnfinished
	}
	fail := func(cause string) outcome {
		p.issue(transform.SeverityError, field, l.link.TargetV5, cause)
		if _, err := st.Fail(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
		}
		return outFailed
	}
	there := func(have []ohip.RelationshipKey) bool {
		return slices.ContainsFunc(have, func(k ohip.RelationshipKey) bool {
			return k.ProfileID == targetID &&
				(k.SourceRelation == rel.SourceRelation && k.TargetRelation == rel.TargetRelation ||
					k.SourceRelation == rel.TargetRelation && k.TargetRelation == rel.SourceRelation)
		})
	}
	read := func() ([]ohip.RelationshipKey, error) { return p.opt.Cloud.ProfileRelationships(ctx, sourceID) }
	have, err := read()
	if err != nil {
		return unknown("relationships: read profile " + sourceID + ": " + err.Error())
	}
	dst := sourceID + ">" + targetID
	if there(have) {
		if _, err := st.Done(ctx, j, dst); err != nil {
			p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
			return outFailed
		}
		return outMatched
	}
	raw, err := json.Marshal(l.link.Body)
	if err != nil {
		return fail(err.Error())
	}
	switch err := p.opt.Cloud.AddProfileRelationship(ctx, sourceID, targetID, raw); {
	case err == nil:
	case ohip.Definite(err) && !isLocked(err):
		return fail(store.Scrub(err.Error()))
	default:
		return unknown(err.Error())
	}
	if have, err = read(); err != nil {
		return unknown("relationships: read profile " + sourceID + ": " + err.Error())
	}
	if !there(have) {
		return fail(fmt.Sprintf("relationship %s/%s with profile %s was accepted by OHIP but is not on profile %s", rel.SourceRelation, rel.TargetRelation, targetID, sourceID))
	}
	if _, err := st.Done(ctx, j, dst); err != nil {
		p.issue(transform.SeverityError, field, l.link.TargetV5, err.Error())
		return outFailed
	}
	return outCreated
}
