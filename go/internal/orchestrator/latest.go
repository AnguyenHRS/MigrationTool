package orchestrator

import (
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// newerVersion tells whether the message (labelA, fileA) is newer than (labelB, fileB): the
// higher OXI label, then the later file name (phase 18e). Reservations, profiles and blocks use
// it, so every kind keeps the same version of a record.
func newerVersion(labelA int64, fileA string, labelB int64, fileB string) bool {
	if labelA != labelB {
		return labelA > labelB
	}
	return fileA > fileB
}

// newestOf groups n versions by key and keeps the newest of each (newerVersion). kept is in the
// order each key was first seen, so a plan is numbered the same whatever the labels; older
// gives, per kept index, the other versions, newest first. An empty key is never grouped: each
// such version is kept and its transform reports the missing key.
func newestOf(n int, key func(int) string, label func(int) int64, file func(int) string) (kept []int, older map[int][]int) {
	older = map[int][]int{}
	slot := map[string]int{} // key -> position in kept
	newer := func(a, b int) bool { return newerVersion(label(a), file(a), label(b), file(b)) }
	for i := 0; i < n; i++ {
		k := key(i)
		at, seen := slot[k]
		if !seen || k == "" {
			slot[k] = len(kept)
			kept = append(kept, i)
			continue
		}
		cur := kept[at]
		if newer(i, cur) {
			kept[at] = i
			older[i] = append(older[cur], cur)
			delete(older, cur)
		} else {
			older[cur] = append(older[cur], i)
		}
	}
	for _, o := range older {
		sort.Slice(o, func(a, b int) bool { return newer(o[a], o[b]) })
	}
	return kept, older
}

// newestMark is in the warning of every older message of a record (isOlderMessage).
const newestMark = ": not posted (Ignore); the newest message is "

// supersededIssue is the warning on an older message of a profile, block, rate plan or package
// (phases 59a, 59i). The file goes to Ignore (user, 2026-12-06), so the text holds "(Ignore)",
// which the app's Check takes as the file's reason; it names the newest file, which is posted or
// set aside to UPDATE.
func supersededIssue(entity, what, id, file string, label int64, keptFile string, keptLabel int64) Issue {
	return Issue{
		Entity: entity, File: file, SrcID: id, Severity: transform.SeverityWarning,
		Problem: olderMessageProblem("older message", what, label, keptFile, keptLabel),
	}
}

// olderMessageProblem is the text of every older message's warning; kind says which message
// ("older message", or a reservation's "share action message (share link only)").
func olderMessageProblem(kind, what string, label int64, keptFile string, keptLabel int64) string {
	return kind + " (OXI label " + strconv.FormatInt(label, 10) + ") of the " + what + newestMark +
		keptFile + " (label " + strconv.FormatInt(keptLabel, 10) + ")"
}

// isOlderMessage tells whether an issue is the warning on an older message of a record (any
// kind), whose file goes to Ignore.
func isOlderMessage(i Issue) bool {
	return i.Severity == transform.SeverityWarning && strings.Contains(i.Problem, newestMark)
}

// latestProfiles keeps one file per V5 profile ID: the newest message (phase 59a, decisions.md
// 2026-12-06). Before, the first file by name was kept and the others were an error; the name
// holds the label, so that was the oldest message. The others are superseded: a warning, never
// posted, and the file goes to Ignore whatever happens to the newest (user, 2026-12-06): an older
// file left in Failed or Pending could be posted alone later, over the newer data. Only profile
// export files come here, never the copies inside reservation or block files.
func latestProfiles(srcs []profileSource) ([]profileSource, []Issue) {
	kept, older := newestOf(len(srcs),
		func(i int) string { return srcs[i].v5 },
		func(i int) int64 { return srcs[i].profile.Label },
		func(i int) string { return srcs[i].file })
	out := make([]profileSource, 0, len(kept))
	var issues []Issue
	for _, k := range kept {
		s := srcs[k]
		for _, o := range older[k] {
			old := srcs[o]
			s.superseded = append(s.superseded, old.file)
			issues = append(issues, supersededIssue(store.EntityProfile, "profile", s.v5, old.file, old.profile.Label, s.file, s.profile.Label))
		}
		out = append(out, s)
	}
	return out, issues
}

// latestBlocks keeps one file per V5 block code: the newest message (phase 59a), as
// latestProfiles. A newest message with status Cancel, Lost or Refused makes the block Ignore,
// its older messages with it (V5's current state, decisions.md 2026-12-06).
func latestBlocks(srcs []blockSource) ([]blockSource, []Issue) {
	kept, older := newestOf(len(srcs),
		func(i int) string { return srcs[i].code },
		func(i int) int64 { return srcs[i].block.Label },
		func(i int) string { return srcs[i].file })
	out := make([]blockSource, 0, len(kept))
	var issues []Issue
	for _, k := range kept {
		s := srcs[k]
		for _, o := range older[k] {
			old := srcs[o]
			s.superseded = append(s.superseded, old.file)
			issues = append(issues, supersededIssue(store.EntityBlock, "block", s.code, old.file, old.block.Label, s.file, s.block.Label))
		}
		out = append(out, s)
	}
	return out, issues
}

// ProfileFile is one parsed profile export file. Superseded (SelectProfiles) lists the files of
// older messages of the same V5 profile.
type ProfileFile struct {
	Path       string
	Profile    *oxi.Profile
	Superseded []string
}

// SelectProfiles picks the profile files of an export the way post and dry run do, for
// validate: the newest message per V5 profile ID (phase 59a). Every file must have a V5 ID.
func SelectProfiles(in []ProfileFile) ([]ProfileFile, []Issue) {
	srcs := make([]profileSource, len(in))
	for i, f := range in {
		srcs[i] = profileSource{v5: strings.TrimSpace(f.Profile.ResortProfileID), file: f.Path, profile: f.Profile}
	}
	kept, issues := latestProfiles(srcs)
	out := make([]ProfileFile, len(kept))
	for i, s := range kept {
		out[i] = ProfileFile{Path: s.file, Profile: s.profile, Superseded: s.superseded}
	}
	return out, issues
}

// BlockFile is one parsed block (allotment) export file. Superseded (SelectBlocks) lists the
// files of older messages of the same block code.
type BlockFile struct {
	Path       string
	Block      *oxi.Block
	Superseded []string
}

// SelectBlocks picks the block files of an export the way post and dry run do, for validate:
// the newest message per block code (phase 59a).
func SelectBlocks(in []BlockFile) ([]BlockFile, []Issue) {
	srcs := make([]blockSource, len(in))
	for i, f := range in {
		srcs[i] = blockSource{code: transform.BlockCode(f.Block), file: f.Path, block: f.Block}
	}
	kept, issues := latestBlocks(srcs)
	out := make([]BlockFile, len(kept))
	for i, s := range kept {
		out[i] = BlockFile{Path: s.file, Block: s.block, Superseded: s.superseded}
	}
	return out, issues
}
