package reviewrun

import (
	"slices"
	"strings"
)

// Carried is what the review of a branch before its pull request made of a
// finding it left open.
type Carried struct {
	// Outcome is carried, unfixed, left or undecided.
	Outcome string
	// Reason is why a fix that was decided did not land.
	Reason string
	// Redesigned names the chain of fixes a redesign was run for, which the
	// finding shares with every other one carried from that chain, and is
	// empty when none was.
	Redesigned string
	// Tried is the other findings of its chain, oldest first.
	Tried []Tried
}

// Tried is one finding of a carried finding's chain, and what was done.
type Tried struct {
	Pass          int64
	Path          string
	Line          int64
	Issue         string
	Outcome       string
	Commit        string
	WasRedesigned bool
}

// Carry adds findings, each with its Carried set, to what the panel found. One
// an existing thread carries is withheld as a reviewer's is. One the panel
// reported too stays one finding, in the panel's words, at the more serious
// severity and introduced if either says so. Every one of them is still
// reported, a withheld one included, since nothing showed it fixed.
func (r *Review) Carry(findings []Finding) {
	r.Reported.Findings = mergeReported(r.Reported.Findings, stillReported(findings, nil, nil))
	keep, suppressed := r.Threads.suppress(findings)
	r.Suppressed = append(r.Suppressed, suppressed...)
	for _, c := range keep {
		i := slices.IndexFunc(r.Findings, func(f Finding) bool { return f.Fingerprint() == c.Fingerprint() })
		if i < 0 {
			r.Findings = append(r.Findings, c)
			continue
		}
		f := &r.Findings[i]
		f.Carried, f.Origin = c.Carried, mergeOrigin(f.Origin, c.Origin)
		if c.Severity.Rank() < f.Severity.Rank() {
			f.Severity = c.Severity
		}
	}
	sortFindings(r.Findings)
}

// At is the finding placed in content, the text its file holds now: on the line
// it names when that is still the line it quotes, and otherwise on the nearest
// line that is. A finding whose quote content does not hold stays where it was.
func (f Finding) At(content string) Finding {
	quote := normaliseEvidence(f.Evidence)
	if !f.HasLine() || quote == "" {
		return f
	}
	best := 0
	for i, text := range strings.Split(content, "\n") {
		if normaliseEvidence(text) == quote && (best == 0 || distance(i+1, *f.StartLine) < distance(best, *f.StartLine)) {
			best = i + 1
		}
	}
	if best == 0 {
		return f
	}
	if f.EndLine != nil {
		end := *f.EndLine + best - *f.StartLine
		f.EndLine = &end
	}
	f.StartLine = &best
	return f
}

func distance(a, b int) int { return max(a-b, b-a) }
