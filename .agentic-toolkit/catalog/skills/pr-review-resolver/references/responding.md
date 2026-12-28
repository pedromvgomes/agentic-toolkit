# Responding

Read by `pr-review-resolver` at Phase 5, before writing the commit and the replies.

## Commit message

The commit message should:
- Summarize what was fixed at a high level in the subject line
- In the body, include a detailed report:
  - Which review findings were addressed (reference them by number)
  - What was changed for each
  - How each change addresses the reviewer's concern

Example:
```
fix: address PR review feedback

Resolved the following review findings:

- Finding 1 (null safety): Added null check in UserService.findById()
  before accessing the response body. This prevents the potential NPE
  flagged by @copilot when the upstream service returns 204.

- Finding 3 (error handling): Replaced generic catch block with specific
  exception types in OrderProcessor. This ensures transient failures
  are retried while validation errors fail fast, as suggested by @reviewer.
```

## Reply to an addressed comment

A lydite thread gets none, as "Lydite threads" in `SKILL.md` says.

For an addressed comment, the reply says:
- What was changed, and in which commit (give its SHA)
- How the scenario is closed: for a thread opened by `agtk code-review`, the finding's
  `Fails when:` inputs or state, and why they no longer lead to the failure
- What now prevents it: the code, guard or type that makes the scenario impossible
- What checks it: the test, assertion or tool that fails if the scenario returns
- Whether the reviewer has any further feedback

## Reply to a dismissal

An agtk finding dismissed under `references/triage.md` is answered once the Dismissal check
agrees, never before; with nobody present, its reason and evidence are the ledger entry's. A
phase that ends `capped` or `stalled` runs the check before it ends, so the cap never keeps this
reply, or a deferral's, from being posted. The
reply answers the finding's `Fails when:` scenario rather than asserting the finding is wrong:

```
agtk: false positive: <reason>

Scenario: <the Fails-when inputs or state, restated>
Impossible because: <path:line of the code that prevents it, and what that code does>
Dismissal check: agreed
```

- **Not worth fixing.** The reason says it is not worth fixing, and `Not worth fixing because:`
  replaces `Impossible because:`, saying what was searched and not found, or why nobody loses
  anything, and citing by `path:line` the callers or code that show it. A dismissal on its `needs`
  lists each unlikely condition there with its `path:line`, and says that the bug is real and why its
  harm is minor.
- **No gain.** The reason says the failure yields nothing, and `No gain because:` replaces
  `Impossible because:`, citing by `path:line` where the input is set, who can write it there,
  and why that access already covers what the failure gives. A `Gap stays because:` line follows, from
  the entry's `gap_because`, so the owner can see a known gap and disagree.
- **No repro.** The reason is `no repro: <what was tried>`, and `Exercised:` replaces
  `Impossible because:`, naming the `path:line` the attempt ran and how.
- **Same risk as an accepted finding.** The entry has a `same_as`. Nothing says the finding is false, so
  the reply carries no marking, and the thread keeps blocking approval as the accepted finding's does:

  ```
  agtk: same risk as an accepted finding: <reason>

  Scenario: <the Fails-when inputs or state, restated>
  Accepted in: <the link of the accepted finding's thread>
  Dismissal check: agreed
  ```

The first line of any other keeps this exact format — the marking opening the reply, a colon, then the
reason on the same line: `agtk code-review approve` reads it, and counts it only from an account that can push
to the repository. A dismissal with no `path:line` that supports it is not a dismissal: the
checker refuses it, and the finding is fixed or escalated instead.

## Reply to a deferral

A deferred finding (`references/triage.md`, "Deferral") is answered once the Dismissal check
agrees. The reply says the scenario holds, why its fix does not belong to this change, and names
the issue that records it. It carries no `agtk: false positive` line, so the thread keeps
waiting for a person and approval waits on it:

```
Deferred, not fixed in this change.

Scenario: <the Fails-when inputs or state, restated>
Not fixed here because: <why the fix belongs elsewhere, with path:line>
Tracked in: <the issue>
```

A deferral the owner chose is not checked, so it is answered once its pass is recorded, and the reply
says whose decision it is:

```
Deferred by the owner, not fixed in this change.

Scenario: <the Fails-when inputs or state, restated>
Decided in: <the link of the owner's answer>
Tracked in: <the issue>
```

## A finding marked unverified

Only a custom review manifest that names a validator marks a finding `unverified`. It is read at
the lowered severity it shows; `filed at` is what the reviewer claimed, kept so the lowering is
visible. The validator neither confirmed nor disproved it, so it is triaged like any other.
