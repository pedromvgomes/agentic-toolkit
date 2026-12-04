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

For an addressed comment, the reply says:
- What was changed, and in which commit (give its SHA)
- How the scenario is closed: for a thread opened by `agtk code-review`, the finding's
  `Fails when:` inputs or state, and why they no longer lead to the failure
- What now prevents it: the code, guard or type that makes the scenario impossible
- What checks it: the test, assertion or tool that fails if the scenario returns
- Whether the reviewer has any further feedback

## Reply to a disputed finding

A thread opened by `agtk code-review` carries a `Fails when:` scenario, and a dispute answers it
rather than asserting the finding is wrong. The reply is:

```
agtk: false positive: <reason>

Scenario: <the Fails-when inputs or state, restated>
Impossible because: <file:line of the code that prevents it, and what that code does>
```

The first line keeps this exact format: `agtk code-review approve` reads it. A dispute that cannot
name code making the scenario impossible is not a dispute. Treat the finding as valid and fix
it, or as below.

## Reply to a finding you can neither fix nor refute

When the scenario cannot be closed inside this change and the code gives no ground to call it
impossible, reply saying so: what you tried, what blocks the fix, and what a person would have
to decide. Post **no** `agtk: false positive` line. Without it the finding keeps blocking
approval, which is the point: the thread is left open for a person, and is listed in the report
as left for a person.

## A finding marked unverified

A finding marked `unverified` is read at the lowered severity it shows. `filed at` is what the
reviewer claimed, kept so the lowering is visible, and is not the severity to act on. Fix or
dispute it as any other finding: the validator neither confirmed nor disproved it, so its
scenario still needs an answer.
