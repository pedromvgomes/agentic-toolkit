// Package bump decides whether a Pin has a newer version worth moving to and
// what that version is.
package bump

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Kind is how a Pin's ref is managed.
type Kind string

const (
	// KindSemver is a tag that is a full semantic version, `v1.2.3` or
	// `pkg/v1.2.3`, compared against the tags sharing its prefix.
	KindSemver Kind = "semver"
	// KindBranch is a branch. Its ref never changes; only the locked commit
	// moves.
	KindBranch Kind = "branch"
	// KindUnmanaged is any other tag — `stable`, `v4`, `v1.2`, `1.2.3` — for
	// which no ordering says what is newer.
	KindUnmanaged Kind = "unmanaged"
)

// Status is the policy's verdict on a Pin.
type Status string

const (
	// StatusUnchanged means nothing newer is available.
	StatusUnchanged Status = "unchanged"
	// StatusProposed means Decision.Target is eligible to move to.
	StatusProposed Status = "proposed"
	// StatusWaiting means something newer exists but none of it is older
	// than the cooldown yet.
	StatusWaiting Status = "waiting"
	// StatusUnmanaged means the ref is a tag the policy does not order.
	StatusUnmanaged Status = "unmanaged"
)

// Tag is one tag a remote advertises.
type Tag struct {
	Name string
	// SHA is the commit the tag points at.
	SHA string
	// Date is the tag's age reference (the later of its commit date and its
	// annotated-tag date). A zero Date marks a tag the caller has not dated;
	// it is never proposed and never reported waiting.
	Date time.Time
}

// Commit is one commit of a branch.
type Commit struct {
	SHA  string
	Date time.Time
}

// Input is everything the policy decides from. It reads no clock and
// contacts no remote.
type Input struct {
	// Ref is the Pin's ref as written; for a ref-less source, the default
	// branch name its lock row holds.
	Ref string
	// LockedSHA is the commit the lockfile pins Ref to, empty when the
	// source has no lock row.
	LockedSHA string
	// Branch reports that Ref names a branch rather than a tag.
	Branch bool

	// Tags are the remote's tags. Only those Newer returns for Ref need a
	// Date; any other tag is consulted for its SHA alone.
	Tags []Tag

	// BranchHead is the branch's current commit.
	BranchHead Commit
	// BranchEligible is the newest commit on the branch's first-parent line
	// at or before Now minus Cooldown, zero when none is.
	BranchEligible Commit
	// LockedDate is the locked commit's committer date, zero when unknown.
	// An eligible commit not after it is the locked commit or one it already
	// contains, so it is never proposed.
	LockedDate time.Time
	// LockedDiverged reports that BranchEligible does not descend from the
	// locked commit and the locked commit does not descend from it, as after a
	// force-push. Such a commit is never proposed.
	LockedDiverged bool

	Now time.Time
	// Cooldown is how old a version must be to be proposed. Zero or less
	// makes every version eligible at once.
	Cooldown time.Duration
}

// Target is a version the Pin could move to.
type Target struct {
	Ref  string
	SHA  string
	Date time.Time
	// EligibleAt is when the target's age reaches the cooldown.
	EligibleAt time.Time
	// Major reports a semver target whose major version is above the
	// current one.
	Major bool
}

// Decision is the policy's verdict on one Pin.
type Decision struct {
	Kind   Kind
	Status Status
	// Target is the version to move to; set only when Status is proposed.
	Target *Target
	// Waiting is a version newer than Target (or than the current one, when
	// nothing is proposed) that is still inside the cooldown.
	Waiting *Target
	// LockOnly reports a move that keeps the ref and changes only the
	// locked commit, which is every move of a branch.
	LockOnly bool
	// Diverged reports a branch whose eligible commit is not a descendant of
	// the locked one, so nothing is proposed: moving there would take the lock
	// off the line it was on.
	Diverged bool
	// Retagged reports that the remote's tag named Ref points at RetagSHA,
	// not at the locked commit. The retagged commit is never proposed.
	Retagged bool
	RetagSHA string
}

// Decide applies the bump policy to one Pin.
func Decide(in Input) Decision {
	if in.Branch {
		return decideBranch(in)
	}
	cur, ok := parseVersion(in.Ref)
	if !ok {
		return Decision{Kind: KindUnmanaged, Status: StatusUnmanaged}
	}
	d := Decision{Kind: KindSemver, Status: StatusUnchanged}
	if in.LockedSHA != "" {
		for _, t := range in.Tags {
			if t.Name == in.Ref && t.SHA != in.LockedSHA {
				d.Retagged, d.RetagSHA = true, t.SHA
			}
		}
	}
	for _, t := range Newer(in.Ref, in.Tags) {
		if t.Date.IsZero() {
			continue
		}
		v, _ := parseVersion(t.Name)
		target := &Target{
			Ref:        t.Name,
			SHA:        t.SHA,
			Date:       t.Date,
			EligibleAt: eligibleAt(t.Date, in.Cooldown),
			Major:      semver.Major(v.version) != semver.Major(cur.version),
		}
		if Eligible(t.Date, in.Now, in.Cooldown) {
			d.Status, d.Target = StatusProposed, target
			return d
		}
		if d.Waiting == nil {
			d.Status, d.Waiting = StatusWaiting, target
		}
	}
	return d
}

// Newer returns the tags in tags that the policy would move ref to, newest
// first: full semantic versions sharing ref's prefix and above ref, with
// pre-releases only when ref is itself one. It returns nothing for a ref
// that is not a full semantic version. A caller dating tags lazily dates them
// in this order and stops at the first eligible one.
func Newer(ref string, tags []Tag) []Tag {
	cur, ok := parseVersion(ref)
	if !ok {
		return nil
	}
	allowPre := semver.Prerelease(cur.version) != ""
	var out []Tag
	for _, t := range tags {
		v, ok := parseVersion(t.Name)
		if !ok || v.prefix != cur.prefix {
			continue
		}
		if semver.Prerelease(v.version) != "" && !allowPre {
			continue
		}
		if semver.Compare(v.version, cur.version) <= 0 {
			continue
		}
		out = append(out, t)
	}
	slices.SortStableFunc(out, func(a, b Tag) int {
		va, _ := parseVersion(a.Name)
		vb, _ := parseVersion(b.Name)
		return cmp.Or(semver.Compare(vb.version, va.version), strings.Compare(a.Name, b.Name))
	})
	return out
}

func decideBranch(in Input) Decision {
	d := Decision{Kind: KindBranch, Status: StatusUnchanged, LockOnly: true}
	if in.BranchHead.SHA == "" || in.BranchHead.SHA == in.LockedSHA {
		return d
	}
	e := in.BranchEligible
	if e.SHA != "" && in.LockedDiverged {
		d.Diverged = true
	} else if e.SHA != "" && e.SHA != in.LockedSHA &&
		(in.LockedDate.IsZero() || e.Date.After(in.LockedDate)) {
		d.Status = StatusProposed
		d.Target = &Target{Ref: in.Ref, SHA: e.SHA, Date: e.Date, EligibleAt: eligibleAt(e.Date, in.Cooldown)}
	}
	if in.BranchHead.SHA != e.SHA {
		h := in.BranchHead
		d.Waiting = &Target{Ref: in.Ref, SHA: h.SHA, Date: h.Date, EligibleAt: eligibleAt(h.Date, in.Cooldown)}
		if d.Status == StatusUnchanged {
			d.Status = StatusWaiting
		}
	}
	return d
}

// version is a tag split into the prefix it is compared within and its
// semantic version.
type version struct {
	prefix  string
	version string
}

// parseVersion splits a tag at its last `/` and accepts it only when the
// remainder is a full `vMAJOR.MINOR.PATCH` semantic version. semver alone
// accepts `v4` and `v1.2` as shorthands; a tag written that way names a moving
// line, not a release, so it is rejected here.
func parseVersion(tag string) (version, bool) {
	prefix, v := "", tag
	if i := strings.LastIndex(tag, "/"); i >= 0 {
		prefix, v = tag[:i+1], tag[i+1:]
	}
	if !semver.IsValid(v) {
		return version{}, false
	}
	core, _, _ := strings.Cut(v, "+")
	core, _, _ = strings.Cut(core, "-")
	if strings.Count(core, ".") != 2 {
		return version{}, false
	}
	return version{prefix: prefix, version: v}, true
}

// Eligible reports whether a version dated date is old enough at now: a
// cooldown of zero or less makes every version eligible.
func Eligible(date, now time.Time, cooldown time.Duration) bool {
	return cooldown <= 0 || !date.Add(cooldown).After(now)
}

func eligibleAt(date time.Time, cooldown time.Duration) time.Time {
	return date.Add(max(cooldown, 0))
}
