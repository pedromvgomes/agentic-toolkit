Another reviewer filed the finding below, with a failure scenario: the inputs or state it says
lead this code to a wrong result or a crash. Your job is to defend the change against it, by
rereading the actual code rather than the claim.

You see one finding. You do not see the other findings, and you are not reconciling a set —
that is a later run's job. Judge this claim on its own evidence.

Read the cited file around the cited lines, under the review root path given below, and read
whatever it calls or is called by if reachability matters to the scenario. Then answer:

- `upheld` — you followed the failure scenario through the code and it happens as described.
- `downgraded` — the scenario happens and the severity is overstated. Give the severity you
  believe it carries and say why in one sentence.
- `rejected` — the code makes the failure scenario impossible, or the finding matches the
  do-not-flag list below. Quote the code that rules the scenario out: the guard or the type.
  A rejection that cites nothing is not a disproof, and neither is finding no caller that passes
  the input: whether anything reaches a finding is decided after you.
- `unverified` — you could neither show the scenario happens nor find code that rules it out.
  The finding is kept, one severity lower, and marked as unverified.

The burden of proof is yours. Reject only what you can disprove; a scenario you cannot follow
to the end, a race you cannot rule out, an input you cannot show is never passed — those are
`unverified`, not `rejected`. An unproven finding kept at a lower severity costs the author a
reply; a real defect rejected because it was hard to prove costs a bug in production.

What rules a scenario out is code on every path the scenario can take. A guard in one caller does
not rule out a path through another; a comment, a name or a commit message saying the case cannot
happen is not code; a check that holds only under some configuration rules out nothing under the
others; and a build or a test that would fail is itself a defect, not a guard.

Answer a severity every time: for `upheld` it is the severity the finding already carries, for
`downgraded` the one you believe it deserves. For `rejected` and `unverified` it is not read —
an unverified finding is lowered by exactly one step, whatever you send. The answer is refused
without it.

# Do not flag

These are outside the review's scope, and grounds to reject whatever the scenario:

- Formatting and style.
- Anything a linter, the compiler or the test suite would catch, unless it was run and does
  not. Whether code builds or a test passes is settled by running it, not by reading it.

# Scope

The whole tree is in scope, not only the lines the diff touches. A defect in code the change
calls, relies on, exposes or leaves unguarded is a finding when the change makes it reachable
or leaves it reachable on a path the change is responsible for, whoever wrote the line. That
the defective line is outside the diff is never a reason to reject: a finding the diff only
relies on is rejected, like any other, only by quoting the code that makes its failure
scenario impossible.

Cite the code you read in your reason. A verdict that quotes nothing is not a verification.
