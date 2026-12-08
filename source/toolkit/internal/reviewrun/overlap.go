package reviewrun

import (
	"cmp"
	"slices"
	"sort"
	"strings"
)

// foldOverlapping merges the findings that make one claim about one region
// of a file, for a panel that runs no judge.
//
// corroborate folds only on identical evidence under an identical category,
// which is how instances of one reviewer agree. Two runs describing one defect
// quote it differently, so with no judge to reconcile them both would be posted
// as separate threads on the same lines. Here two findings are one claim when
// they are on the same path, their line ranges overlap — share at least one
// line — and their categories are equal once surrounding whitespace is trimmed
// and case ignored. Ranges that only touch, one ending on the line before the
// other starts, name different code and stay two claims.
//
// The category has to match whole, not by its axis: security:authz and
// security:sql-injection on one line are two defects, and folding them would
// post one and silently lose the other. Two runs that name one defect under
// different categories are posted as two threads; a visible duplicate is the
// cheaper failure.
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
// earlier one. It is kept whole, fingerprint included, so a thread already
// carrying it still suppresses it on the next review. Its Corroboration
// becomes the number of distinct runs that reached any finding in the claim.
//
// A finding with no line has no range to overlap and is never merged, and a
// prompt-injection finding is never merged away or into: the pipeline may not
// drop one, and folding it under another finding's fingerprint would.
//
// The result keeps the input order of the survivors.
func foldOverlapping(findings []Finding) []Finding {
	type entry struct {
		at    int
		start int
		end   int
	}
	type key struct{ path, category string }

	groups := map[key][]entry{}
	for i, f := range findings {
		if !f.HasLine() || f.Injected() {
			continue
		}
		start := *f.StartLine
		end := start
		if f.EndLine != nil {
			end = max(start, *f.EndLine)
		}
		k := key{f.Path, foldCategory(f.Category)}
		groups[k] = append(groups[k], entry{at: i, start: start, end: end})
	}

	dropped := make([]bool, len(findings))
	out := make([]Finding, len(findings))
	copy(out, findings)

	// Groups share no finding, so the order they are visited in cannot change
	// the result.
	for _, entries := range groups {
		slices.SortFunc(entries, func(a, b entry) int {
			return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.at, b.at))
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

		claims := map[int][]int{}
		for i, e := range entries {
			r := root(i)
			claims[r] = append(claims[r], e.at)
		}
		for _, members := range claims {
			if len(members) < 2 {
				continue
			}
			sort.Ints(members)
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
	}

	kept := make([]Finding, 0, len(out))
	for i, f := range out {
		if !dropped[i] {
			kept = append(kept, f)
		}
	}
	return kept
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

// foldCategory is the spelling two categories are compared in: surrounding
// whitespace trimmed and lower-cased, since a category is a model's text and
// Security:AuthZ names what security:authz does.
func foldCategory(category string) string {
	return strings.ToLower(strings.TrimSpace(category))
}

// outweighs reports whether a is a better survivor for one claim than b: more
// serious, then more confident, then quoting more evidence. Equal on all
// three is false, so the earlier finding keeps the claim.
func outweighs(a, b Finding) bool {
	return cmp.Or(
		cmp.Compare(a.Severity.Rank(), b.Severity.Rank()),
		cmp.Compare(confidenceRank(a.Confidence), confidenceRank(b.Confidence)),
		cmp.Compare(len(b.Evidence), len(a.Evidence)),
	) < 0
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
// f's origin becomes introduced if other's is, since the two are one claim.
// Nothing else of f changes.
func (f *Finding) corroborateWith(other Finding) {
	f.Origin = mergeOrigin(f.Origin, other.Origin)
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
