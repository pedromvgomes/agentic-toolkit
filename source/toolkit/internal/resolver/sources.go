package resolver

import (
	"cmp"
	"slices"
	"strings"
)

// srcKey identifies a source by (URL, Ref, SHA, Live). Distinct refs of the
// same URL are distinct lockfile entries. One (URL, Ref) can stand at two
// commits in one plan: an ephemeral stack resolves its own ref live while the
// entry manifest reads the same ref at its locked commit, and keying on the
// ref alone would keep whichever was added first and misreport the other's
// commit. Live keeps a live resolution apart from a pin at the same commit.
type srcKey struct {
	URL, Ref, SHA string
	Live          bool
}

// sourceTable accumulates sources keyed by srcKey. The first add wins on
// Kind: subsequent adds with the same key are no-ops, so a SourceStack pin
// cannot be downgraded by a later SourceDefinition with the same key.
type sourceTable struct {
	byKey map[srcKey]PlannedSource
	order []srcKey // insertion order, used for SourceStack ordering
}

func newSourceTable() *sourceTable {
	return &sourceTable{byKey: map[srcKey]PlannedSource{}}
}

// add records a source that a reference to asked resolved to. Returns true if
// this call inserted a new entry, false if the key already existed (and the
// existing entry was kept, marked Default when asked names no ref).
func (t *sourceTable) add(url, asked string, rr ResolvedRef, kind SourceKind) bool {
	k := srcKey{URL: url, Ref: rr.Ref, SHA: rr.SHA, Live: rr.Live}
	if s, ok := t.byKey[k]; ok {
		s.Default = s.Default || asked == ""
		t.byKey[k] = s
		return false
	}
	t.byKey[k] = PlannedSource{URL: url, Ref: rr.Ref, SHA: rr.SHA, Kind: kind, Live: rr.Live, Default: asked == ""}
	t.order = append(t.order, k)
	return true
}

// orderedSources returns the table in deterministic order:
//
//   - SourceStack entries first, in insertion (visit) order.
//   - SourceDefinition entries next, sorted by (URL, Ref, SHA), a pinned
//     entry before a live one of the same commit.
func (t *traversalState) orderedSources() []PlannedSource {
	out := make([]PlannedSource, 0, len(t.sources.byKey))
	emitted := make(map[srcKey]bool, len(t.sources.byKey))

	for _, k := range t.sources.order {
		s := t.sources.byKey[k]
		if s.Kind != SourceStack {
			continue
		}
		out = append(out, s)
		emitted[k] = true
	}

	rest := make([]PlannedSource, 0, len(t.sources.byKey))
	for k, s := range t.sources.byKey {
		if emitted[k] {
			continue
		}
		rest = append(rest, s)
	}
	slices.SortFunc(rest, func(a, b PlannedSource) int {
		return cmp.Or(
			strings.Compare(a.URL, b.URL),
			strings.Compare(a.Ref, b.Ref),
			strings.Compare(a.SHA, b.SHA),
			liveRank(a.Live)-liveRank(b.Live),
		)
	})
	out = append(out, rest...)
	return out
}

// liveRank orders a pinned source (0) before a live one (1).
func liveRank(live bool) int {
	if live {
		return 1
	}
	return 0
}
