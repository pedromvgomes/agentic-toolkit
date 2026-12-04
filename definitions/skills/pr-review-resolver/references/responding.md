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
- How the change addresses the concern
- Whether the reviewer has any further feedback
