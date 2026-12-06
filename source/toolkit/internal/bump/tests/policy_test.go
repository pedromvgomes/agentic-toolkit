package tests

import (
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
)

var policyNow = time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)

const week = 7 * 24 * time.Hour

// daysAgo is a date n days before policyNow.
func daysAgo(n int) time.Time { return policyNow.AddDate(0, 0, -n) }

func tag(name, sha string, age int) bump.Tag {
	return bump.Tag{Name: name, SHA: sha, Date: daysAgo(age)}
}

func tagInput(ref string, tags ...bump.Tag) bump.Input {
	return bump.Input{Ref: ref, LockedSHA: "locked", Tags: tags, Now: policyNow, Cooldown: week}
}

func TestTheHighestStableVersionOlderThanTheCooldownIsProposed(t *testing.T) {
	d := bump.Decide(tagInput("v1.0.0",
		tag("v1.0.0", "locked", 100),
		tag("v1.1.0", "a", 30),
		tag("v1.2.0", "b", 10),
		tag("v1.0.5", "c", 20),
	))
	if d.Kind != bump.KindSemver || d.Status != bump.StatusProposed {
		t.Fatalf("decision = %+v, want a proposed semver pin", d)
	}
	if d.Target.Ref != "v1.2.0" || d.Target.SHA != "b" || d.LockOnly {
		t.Errorf("target = %+v, want v1.2.0 at b as a ref move", d.Target)
	}
	if d.Waiting != nil {
		t.Errorf("waiting = %+v, want none", d.Waiting)
	}
}

func TestANewerVersionInsideTheCooldownIsReportedWaitingWithItsEligibleDate(t *testing.T) {
	d := bump.Decide(tagInput("v1.0.0",
		tag("v1.0.0", "locked", 100),
		tag("v1.1.0", "a", 30),
		tag("v1.2.0", "b", 3),
	))
	if d.Status != bump.StatusProposed || d.Target.Ref != "v1.1.0" {
		t.Fatalf("decision = %+v, want v1.1.0 proposed", d)
	}
	if d.Waiting == nil || d.Waiting.Ref != "v1.2.0" {
		t.Fatalf("waiting = %+v, want v1.2.0", d.Waiting)
	}
	if want := daysAgo(3).Add(week); !d.Waiting.EligibleAt.Equal(want) {
		t.Errorf("eligible at %v, want %v", d.Waiting.EligibleAt, want)
	}

	only := bump.Decide(tagInput("v1.0.0", tag("v1.2.0", "b", 3)))
	if only.Status != bump.StatusWaiting || only.Target != nil || only.Waiting.Ref != "v1.2.0" {
		t.Errorf("decision = %+v, want waiting on v1.2.0 with nothing proposed", only)
	}
}

func TestAZeroCooldownMakesEveryVersionEligible(t *testing.T) {
	in := tagInput("v1.0.0", tag("v1.2.0", "b", 0))
	in.Cooldown = 0
	d := bump.Decide(in)
	if d.Status != bump.StatusProposed || d.Target.Ref != "v1.2.0" {
		t.Errorf("decision = %+v, want v1.2.0 proposed", d)
	}
}

func TestAMajorJumpIsFlagged(t *testing.T) {
	d := bump.Decide(tagInput("v1.4.0", tag("v2.0.0", "b", 30)))
	if d.Status != bump.StatusProposed || !d.Target.Major {
		t.Errorf("decision = %+v, want v2.0.0 proposed and flagged major", d)
	}
	minor := bump.Decide(tagInput("v1.4.0", tag("v1.5.0", "b", 30)))
	if minor.Target == nil || minor.Target.Major {
		t.Errorf("decision = %+v, want v1.5.0 proposed and not flagged major", minor)
	}
}

func TestAPreReleaseIsConsideredOnlyWhenTheCurrentPinIsOne(t *testing.T) {
	stable := bump.Decide(tagInput("v1.0.0", tag("v1.1.0-rc.1", "rc", 30)))
	if stable.Status != bump.StatusUnchanged {
		t.Errorf("decision = %+v, want a stable pin to ignore a pre-release", stable)
	}
	pre := bump.Decide(tagInput("v1.1.0-rc.1",
		tag("v1.1.0-rc.2", "rc2", 30),
		tag("v1.0.9", "old", 30),
	))
	if pre.Status != bump.StatusProposed || pre.Target.Ref != "v1.1.0-rc.2" {
		t.Errorf("decision = %+v, want v1.1.0-rc.2 proposed", pre)
	}
}

func TestAPrefixedVersionIsComparedOnlyWithinItsPrefix(t *testing.T) {
	d := bump.Decide(tagInput("pkg/v1.2.3",
		tag("v9.0.0", "bare", 30),
		tag("other/v5.0.0", "other", 30),
		tag("pkg/v1.3.0", "pkg", 30),
	))
	if d.Status != bump.StatusProposed || d.Target.Ref != "pkg/v1.3.0" || d.Target.Major {
		t.Errorf("decision = %+v, want pkg/v1.3.0 proposed without a major flag", d)
	}
	bare := bump.Decide(tagInput("v1.0.0", tag("pkg/v2.0.0", "pkg", 30)))
	if bare.Status != bump.StatusUnchanged {
		t.Errorf("decision = %+v, want an unprefixed pin to ignore a prefixed tag", bare)
	}
}

func TestATagThatIsNotAFullVersionIsUnmanaged(t *testing.T) {
	for _, ref := range []string{"stable", "v4", "v1.2", "1.2.3"} {
		d := bump.Decide(tagInput(ref, tag("v5.0.0", "b", 30), tag(ref, "moved", 1)))
		if d.Kind != bump.KindUnmanaged || d.Status != bump.StatusUnmanaged || d.Target != nil || d.Retagged {
			t.Errorf("%s: decision = %+v, want unmanaged with no target", ref, d)
		}
	}
}

func TestTheSameTagAtADifferentCommitIsARetagAndIsNotProposed(t *testing.T) {
	d := bump.Decide(tagInput("v1.0.0", tag("v1.0.0", "moved", 30)))
	if !d.Retagged || d.RetagSHA != "moved" {
		t.Errorf("decision = %+v, want a retag to moved", d)
	}
	if d.Status != bump.StatusUnchanged || d.Target != nil {
		t.Errorf("decision = %+v, want the retagged commit not proposed", d)
	}
}

func TestAnUndatedTagIsNeitherProposedNorWaiting(t *testing.T) {
	d := bump.Decide(tagInput("v1.0.0",
		bump.Tag{Name: "v1.1.0", SHA: "a"},
		tag("v1.2.0", "b", 3),
	))
	if d.Status != bump.StatusWaiting || d.Target != nil || d.Waiting.Ref != "v1.2.0" {
		t.Errorf("decision = %+v, want waiting on v1.2.0 with nothing proposed", d)
	}
}

func TestNewerListsTheCandidatesNewestFirst(t *testing.T) {
	got := bump.Newer("v1.0.0", []bump.Tag{
		{Name: "v1.1.0"}, {Name: "v0.9.0"}, {Name: "v2.0.0"}, {Name: "v1.0.0"},
		{Name: "v1.10.0"}, {Name: "v3.0.0-rc.1"}, {Name: "stable"},
	})
	want := []string{"v2.0.0", "v1.10.0", "v1.1.0"}
	if len(got) != len(want) {
		t.Fatalf("newer = %+v, want %v", got, want)
	}
	for i := range want {
		if got[i].Name != want[i] {
			t.Errorf("newer[%d] = %s, want %s", i, got[i].Name, want[i])
		}
	}
}

func branchInput() bump.Input {
	return bump.Input{
		Ref: "main", LockedSHA: "locked", Branch: true,
		LockedDate: daysAgo(60),
		Now:        policyNow, Cooldown: week,
	}
}

func TestABranchMovesOnlyItsLockedCommit(t *testing.T) {
	in := branchInput()
	in.BranchHead = bump.Commit{SHA: "eligible", Date: daysAgo(20)}
	in.BranchEligible = in.BranchHead
	d := bump.Decide(in)
	if d.Kind != bump.KindBranch || d.Status != bump.StatusProposed || !d.LockOnly {
		t.Fatalf("decision = %+v, want a proposed lock-only branch move", d)
	}
	if d.Target.Ref != "main" || d.Target.SHA != "eligible" || d.Waiting != nil {
		t.Errorf("decision = %+v, want main kept and moved to eligible", d)
	}
}

func TestABranchWhoseHeadIsInsideTheCooldownProposesTheOlderCommitAndWaitsOnTheHead(t *testing.T) {
	in := branchInput()
	in.BranchHead = bump.Commit{SHA: "head", Date: daysAgo(2)}
	in.BranchEligible = bump.Commit{SHA: "eligible", Date: daysAgo(20)}
	d := bump.Decide(in)
	if d.Status != bump.StatusProposed || d.Target.SHA != "eligible" {
		t.Fatalf("decision = %+v, want eligible proposed", d)
	}
	if d.Waiting == nil || d.Waiting.SHA != "head" || !d.Waiting.EligibleAt.Equal(daysAgo(2).Add(week)) {
		t.Errorf("waiting = %+v, want head eligible a week after its date", d.Waiting)
	}
}

func TestABranchWhoseEligibleCommitIsNotAfterTheLockedOneOnlyWaits(t *testing.T) {
	in := branchInput()
	in.LockedDate = daysAgo(10)
	in.BranchHead = bump.Commit{SHA: "head", Date: daysAgo(2)}
	in.BranchEligible = bump.Commit{SHA: "older", Date: daysAgo(20)}
	d := bump.Decide(in)
	if d.Status != bump.StatusWaiting || d.Target != nil || d.Waiting.SHA != "head" {
		t.Errorf("decision = %+v, want waiting on head with nothing proposed", d)
	}
}

func TestABranchAtItsLockedCommitIsUnchanged(t *testing.T) {
	in := branchInput()
	in.BranchHead = bump.Commit{SHA: "locked", Date: daysAgo(60)}
	in.BranchEligible = in.BranchHead
	d := bump.Decide(in)
	if d.Status != bump.StatusUnchanged || d.Target != nil || d.Waiting != nil {
		t.Errorf("decision = %+v, want unchanged", d)
	}
}

func TestABranchWhoseLockedCommitIsOffTheEligibleLineProposesNothing(t *testing.T) {
	in := branchInput()
	in.LockedDate = time.Time{}
	in.LockedDiverged = true
	in.BranchHead = bump.Commit{SHA: "head", Date: daysAgo(20)}
	in.BranchEligible = in.BranchHead
	d := bump.Decide(in)
	if d.Status == bump.StatusProposed || d.Target != nil || !d.Diverged {
		t.Errorf("decision = %+v, want diverged with nothing proposed", d)
	}
}

func TestAZeroCooldownProposesAVersionDatedAfterNow(t *testing.T) {
	in := tagInput("v1.0.0", tag("v1.2.0", "b", -3))
	in.Cooldown = 0
	d := bump.Decide(in)
	if d.Status != bump.StatusProposed || d.Target.Ref != "v1.2.0" {
		t.Errorf("decision = %+v, want a version dated after now proposed under a zero cooldown", d)
	}
}

func TestAVersionExactlyAsOldAsTheCooldownIsEligible(t *testing.T) {
	d := bump.Decide(tagInput("v1.0.0", tag("v1.2.0", "b", 7)))
	if d.Status != bump.StatusProposed || d.Target.Ref != "v1.2.0" {
		t.Errorf("decision = %+v, want a version exactly a cooldown old proposed", d)
	}
}

func TestAPrefixIsTheTagUpToItsLastSlash(t *testing.T) {
	d := bump.Decide(tagInput("/v1.0.0", tag("/v1.1.0", "a", 30)))
	if d.Kind != bump.KindSemver || d.Status != bump.StatusProposed || d.Target.Ref != "/v1.1.0" {
		t.Errorf("decision = %+v, want a tag whose prefix is a lone slash managed as semver", d)
	}
	if got := bump.Newer("xa/v1.0.0", []bump.Tag{{Name: "xb/v1.1.0"}}); len(got) != 0 {
		t.Errorf("newer = %+v, want prefixes that differ in their last character kept apart", got)
	}
	if got := bump.Newer("xa/v1.0.0", []bump.Tag{{Name: "xa/v1.1.0"}}); len(got) != 1 {
		t.Errorf("newer = %+v, want the one tag sharing the prefix", got)
	}
}

func TestVersionsEqualApartFromBuildMetadataAreOrderedByName(t *testing.T) {
	got := bump.Newer("v1.0.0", []bump.Tag{{Name: "v1.1.0+b"}, {Name: "v1.1.0+a"}, {Name: "v1.1.0+c"}})
	want := []string{"v1.1.0+a", "v1.1.0+b", "v1.1.0+c"}
	if len(got) != len(want) {
		t.Fatalf("newer = %+v, want %v", got, want)
	}
	for i := range want {
		if got[i].Name != want[i] {
			t.Errorf("newer[%d] = %s, want %s", i, got[i].Name, want[i])
		}
	}
}
