# A panel may carry reviewers for the critical surface

Extends `docs/adr/0010-escalation-is-rules-a-person-reads.md` and
`docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md`.

ADR 0043 makes the built-in review one reviewer per provider, and an **Escalation** raises the
whole **Panel** when a change is risky. That spends a deeper review on every file of the change,
including the ones nobody needed it for, and says nothing about the files a repo already knows
matter most. A reviewer shown a few files and told they are a chunk of a larger change finds
defects a reviewer reading the whole diff misses in those same files. A spike on three
ReviewBench pull requests measured it with the built-in `unified` reviewer on Claude: files were
chosen from what the full-diff reviewer had missed, and a fresh full-diff run recovered about 5%
of those defects where the focused run recovered about 24%, under two judges, pooled over the
three. One of the three showed no effect. No high-severity defect was recovered by either arm,
most misses were found by neither, and the golden findings were written mostly by model
reviewers. The effect is real in that sample and small. It says nothing about how many missed
defects sit in critical files, because the spike chose its files by where the misses were.

## Decision

**A repo declares a critical surface.** The **Review manifest** gains a top-level `critical:`
node. `paths` is a list of globs. In a context that posts the manifest is read from the base
ref, like `exclude`, so a branch cannot declare its own files non-critical. The surface is the union of its sources, and is evaluated
against the reviewable changed files only: a file an exclusion removes reaches no reviewer and
is never critical. Each source takes the change as changed files with their changed line ranges
and returns the changed files that are critical, a reason for each, and the changed files it
could not classify. `explain` prints the reasons. A file no source could classify is reported
and is never read as non-critical; it does not by itself put the critical-focused scope on the
plan. A manifest names a source only by its key and never a command to run, so declaring a
source cannot execute anything.

**A panel's reviewers fill one of two scopes.** `reviewers` is a list, which means `full-diff`,
or a map with a `full-diff` list and a `critical-focused` list. The word is *scope* because
*role* already means reviewer, judge or validator on every run. A `critical-focused` reviewer
is shown only the diff of the changed critical files, with a section agtk inserts at run time
that says how many files the change touches, that the reviewer was given a chunk of them
selected for focused review, and lists the other changed paths by name. The section keeps
ADR 0007's rule: a `security:prompt-injection` finding is reported whatever files the reviewer
was shown. The prompt file stays static text, because the section depends on the change. The
reviewer can still read the whole tree. The same reviewer may fill both scopes; the scope
decides what it is shown. A critical-focused run's label carries its scope, so two runs of one
reviewer stay distinct in reports and JSON. Quorum and `solo` apply to a reviewer in either
scope as they do today, and `solo` may name a reviewer either scope lists. The review notes a
critical-focused run receives are those that apply to the files it is shown.

**The scope is on the plan only when it can matter.** Its runs join the panel's when the panel
lists such a reviewer, the surface is non-empty, a critical file is in the change, and the
critical files are fewer than the reviewable changed files. When every changed file is
critical, the full-diff reviewers already give those files the whole review, and a focused run
would repeat it at the same cost under text that is false; `explain` says so. In every other
review the panel is exactly what it would have been, so a repo that declares nothing sees
nothing, and none of these cases is a gap. A re-review evaluates the surface against its delta,
and `--full` against the whole change. When the scope's runs are on the plan and do not answer,
after the **Fallback panel**, the review is partial like any other unanswered run.

**Everything downstream is unchanged.** There is still one panel per review. The judge, the
validator, the fold of overlapping findings, the fallback and the partial rules see the
`full-diff` and `critical-focused` runs together, and agreement between runs is counted across
both, as ADR 0044's fold already counts distinct runs. The scope is recorded in the run report
and not in the posted marker, so what `reviewpost` and `reviewapprove` read is unchanged; the
posted body says in one line that the critical-focused reviewers ran. Where a report counts
agreement it says runs, not independent instances, since two scopes of one reviewer share a
model and a prompt.

**A fallback panel carries the scope its declarer does.** A panel that lists critical-focused
reviewers is refused at parse time when its fallback lists none, because the review would
otherwise be complete with the scope silently gone. The fallback's provider is checked against
every reviewer of the panel, in both scopes, since a shared provider recurs into the same block.

**A panel's cost for ordering counts the `full-diff` scope only.** An escalation's "highest
wins" and a fallback panel's cost floor compare what the panel always spends. Counting a
conditional scope would rank a panel higher for reviewers that may never run.

**An escalation never targets the scope.** It raises the panel, and the scope follows the panel.

**All four built-in panels list a `critical-focused` reviewer** on their own provider, which is
the `unified` reviewer, so a change raised to `secured` keeps the focused run. The built-in
manifest declares no paths, so the scope is inert until a repo declares a surface. The codex
pairing has not been measured; the spike ran Claude only.

## Considered and rejected

**A second, additive panel for the critical files, forked beside the chosen one.** The review
runs one panel to completion, with its judge, validator and fold inside it. Two concurrent
panels would need a shared scheduler, panel tags on runs so completeness stays correct, a merge
across two sets of findings and a posting that names two panels, and would give two verdicts to
a defect both found. A scope in the panel buys the same without any of it.

**A reviewer-level scope.** A scope belongs to what a reviewer is shown in this review, not to
the reviewer's definition. The same reviewer fills both scopes.

**Counting agreement within a scope.** The fold counts distinct runs on overlapping lines under
one category, and a defect seen by a full-diff run and a focused run was seen twice from two
views of the change. Stopping that needs code and removes a real signal.

**Dependents of the critical declarations as extra context.** The spike showed plain focus is
enough to recover defects; dependents are a different lever, unmeasured, and the review reads
the tree anyway.

**Per-scope entries in `defaults`.** The panel carries both scopes, so a context names one panel
as it does today.

**Deriving the surface from the files that hold missed defects.** That is how the spike chose
files and it cannot be done in production, where a repo declares what matters.

## Consequences

A repo that wants the built-in roster and its own critical surface says `inherit` for every
other node and declares `critical:` (ADR 0057). A path list rots when nobody maintains it;
identifying the surface by what the code depends on is a separate source behind the same
contract, and the contract is the only thing the two share.
