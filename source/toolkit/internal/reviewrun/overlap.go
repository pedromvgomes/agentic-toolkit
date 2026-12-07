package reviewrun

import (
	"sort"
	"strings"
)

// foldOverlapping merges the findings that make one claim about one region
// of a file, for a panel that runs no judge.
//
// corroborate folds only on identical evidence under an identical category,
// which is how instances of one reviewer agree. Two different reviewers
// describing one defect quote it differently and file it under a different
// sub-category, so with no judge to reconcile them both would be posted as
// separate threads on the same lines. Here two findings are one claim when
// they are on the same path, their line ranges overlap — share at least one
// line — and their category axis, the part before the first ':', is the same.
// Ranges that only touch, one ending on the line before the other starts, name
// different code and stay two claims.
//
// Only findings from different runs fold. One run that filed two findings
// meant two claims, however close they sit, so a claim never holds two
// findings one run reached. Overlap is followed transitively, so a chain of
// findings each overlapping the next is one claim, except that the chain stops
// where the next link would bring a run in twice: a third run's finding
// overlapping two findings of one run joins the first of them by line order and
// leaves the other standing alone.
//
// The survivor of a claim is its most serious finding, then the more
// confident, then the one quoting more evidence; a tie past that keeps the
// earlier one. It is kept whole, fingerprint included, and only its
// fingerprint is posted. A later review whose runs report the claim again
// reports every finding of it again, so suppression withholds the whole claim
// when any finding of it matches a thread (suppressClaims): matching the
// survivor alone would post the findings that lost the fold, which no longer
// have a survivor to fold into. Its Corroboration becomes the number of
// distinct runs that reached any finding in the claim.
//
// A finding with no line has no range to overlap and is never merged, and a
// prompt-injection finding is never merged away or into: the pipeline may not
// drop one, and folding it under another finding's fingerprint would.
//
// The result keeps the input order of the survivors.
func foldOverlapping(findings []Finding) []Finding {
	dropped := make([]bool, len(findings))
	out := make([]Finding, len(findings))
	copy(out, findings)

	for _, members := range overlapClaims(findings) {
		keep := members[0]
		for _, m := range members[1:] {
			if outweighs(findings[m], findings[keep]) {
				keep = m
			}
		}
		for _, m := range members {
			if m == keep {
				continue
			}
			out[keep].corroborateWith(findings[m])
			dropped[m] = true
		}
	}

	kept := make([]Finding, 0, len(out))
	for i, f := range out {
		if !dropped[i] {
			kept = append(kept, f)
		}
	}
	return kept
}

// overlapClaims groups the findings foldOverlapping folds into one claim, by
// index into findings, under the rules it states. Only claims of two or more
// findings are returned, each in ascending index order.
func overlapClaims(findings []Finding) [][]int {
	type entry struct {
		at    int
		start int
		end   int
	}
	type key struct{ path, axis string }

	groups := map[key][]entry{}
	for i, f := range findings {
		if !f.HasLine() || f.Injected() {
			continue
		}
		start := *f.StartLine
		end := start
		if f.EndLine != nil && *f.EndLine > start {
			end = *f.EndLine
		}
		k := key{f.Path, categoryAxis(f.Category)}
		groups[k] = append(groups[k], entry{at: i, start: start, end: end})
	}

	var claims [][]int
	keys := make([]key, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].path != keys[j].path {
			return keys[i].path < keys[j].path
		}
		return keys[i].axis < keys[j].axis
	})

	for _, k := range keys {
		entries := groups[k]
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].start != entries[j].start {
				return entries[i].start < entries[j].start
			}
			return entries[i].at < entries[j].at
		})
		// parent links each entry to its claim's root, and runs holds the
		// runs a root's claim already contains.
		parent := make([]int, len(entries))
		runs := make([]map[int]bool, len(entries))
		for i, e := range entries {
			parent[i] = i
			runs[i] = map[int]bool{}
			for _, r := range findings[e.at].runs {
				runs[i][r] = true
			}
		}
		root := func(i int) int {
			for parent[i] != i {
				i = parent[i]
			}
			return i
		}
		for i := range entries {
			// Only a shared line counts: a finding on lines 3-5 and one on
			// line 6 name different code. Entries are ordered by start, so
			// the first that starts past i's end ends i's neighbours.
			for j := i + 1; j < len(entries) && entries[j].start <= entries[i].end; j++ {
				ri, rj := root(i), root(j)
				if ri == rj || sharesRun(runs[ri], runs[rj]) {
					continue
				}
				for r := range runs[rj] {
					runs[ri][r] = true
				}
				parent[rj] = ri
			}
		}

		byRoot := map[int][]int{}
		var roots []int
		for i, e := range entries {
			r := root(i)
			if _, seen := byRoot[r]; !seen {
				roots = append(roots, r)
			}
			byRoot[r] = append(byRoot[r], e.at)
		}
		for _, r := range roots {
			members := byRoot[r]
			if len(members) < 2 {
				continue
			}
			sort.Ints(members)
			claims = append(claims, members)
		}
	}
	return claims
}

// sharesRun reports whether one run reached a finding of both claims.
func sharesRun(a, b map[int]bool) bool {
	for r := range a {
		if b[r] {
			return true
		}
	}
	return false
}

// categoryAxis is the part of a category before its first ':', the axis a
// finding was filed under: "security" for "security:injection".
func categoryAxis(category string) string {
	axis, _, _ := strings.Cut(category, ":")
	return axis
}

// outweighs reports whether a is a better survivor for one claim than b: more
// serious, then more confident, then quoting more evidence. Equal on all
// three is false, so the earlier finding keeps the claim.
func outweighs(a, b Finding) bool {
	if ra, rb := a.Severity.Rank(), b.Severity.Rank(); ra != rb {
		return ra < rb
	}
	if ca, cb := confidenceRank(a.Confidence), confidenceRank(b.Confidence); ca != cb {
		return ca < cb
	}
	return len(a.Evidence) > len(b.Evidence)
}

// confidenceRank orders the confidence words most confident first. A word off
// the schema's list ranks below all of them.
func confidenceRank(c string) int {
	switch c {
	case "high":
		return 0
	case "medium":
		return 1
	case "low":
		return 2
	}
	return 3
}

// corroborateWith counts the runs that reached other toward f: their union
// where both carry them, so one run that filed both halves of a claim
// corroborates nothing, and the sum of their counts where either does not.
// Nothing else of f changes.
func (f *Finding) corroborateWith(other Finding) {
	if len(f.runs) == 0 || len(other.runs) == 0 {
		f.Corroboration += other.Corroboration
		return
	}
	union := map[int]bool{}
	for _, r := range f.runs {
		union[r] = true
	}
	for _, r := range other.runs {
		union[r] = true
	}
	runs := make([]int, 0, len(union))
	for r := range union {
		runs = append(runs, r)
	}
	sort.Ints(runs)
	f.runs = runs
	f.Corroboration = len(runs)
}
