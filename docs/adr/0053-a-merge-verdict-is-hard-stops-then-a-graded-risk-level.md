# A merge verdict is hard stops, then a graded risk level

The Factory merges a pull request only when `agtk pr gate` says it may, and `agtk pr assess` is
what puts a judgement about the change into that decision. Both are Go commands that print JSON
and answer by exit code, as `agtk pr wait` does.

## Decision

**Facts are hard stops and are binary.** The pull request is open, not a draft, mergeable, on the
default branch, and its head is the one assessed and approved. Every check and status is green,
lydite included: a pending lydite referral fails the verdict, because no code path of the Factory
clears one. The review App has approved the current head and no thread is unresolved, whoever
wrote it. Merging would not trigger a release, by the paths in the merge manifest. The pull
request belongs to a backlog item in `agtk:in-review`, and carries no hold label. Any failing hard
stop returns `false` with its reason, whatever the risk level.

**Only the judgement about the change is graded.** The risk level is `low`, `medium` or `high`,
and is compared with the repo's merge ceiling after every hard stop holds.

**Deterministic floors set the lowest level; the model may only raise it.** Rules over facts agtk
computes, such as sensitive paths, findings at or above the severity floor and a size limit, each
force a minimum. The assessment's rating can lift the level above that and never
lowers it, so text in a diff can make a merge less likely and never more. A missing, malformed or
stale assessment is `high`.

**The assessment is a comment the App posts**, as a marker bound to a head, through the same App
or Relay path a review uses, and the gate reads it by the App's login from the merge manifest. A
comment any account could write cannot stand in for it, because only the App writes as that login.

**A level above the merge ceiling ends the automation for that pull request.** The Factory stops
and leaves the backlog item `agtk:needs-human`; a person decides from there.

**The verdict names its reason and its head.** `agtk pr gate` exits with a distinct code for may
merge, may not merge and could not determine: a read failure, GraphQL being unavailable included,
must never read as a refusal. Its JSON carries the head SHA it judged, and the Factory merges with
`--match-head-commit` on that head. Until the risk check exists, the gate answers may not merge
with the reason "risk not assessed".

## Considered options

**A skill that reasons over the data.** Rejected: the schema, the head binding and the fail-closed
rule would live as untested prose, which is the reason `pr wait` is Go.

**Grade every signal into one level.** Rejected: a mergeable-looking `low` could then coexist with
a failing check, and a repo's ceiling would hide a failed hard stop.

**The Factory clears a plain lydite referral on a low assessment.** Rejected: a referral is where
lydite hands a call to a person, and lydite's own rule is that nothing but a person removes one.
