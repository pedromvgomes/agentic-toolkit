# Edge cases

Read by `pr-review-resolver` when a run meets one of these cases.

- **No unresolved comments** — if the PR has no open review comments, tell the user and stop.
- **Comments on deleted lines** — if a comment references code that no longer exists (e.g., from
  a previous revision), note this in the analysis and suggest marking it as resolved.
- **Conflicting reviewer opinions** — if two reviewers disagree, present both perspectives and
  let the user decide.
- **Large PRs** — if there are many comments (>15), consider grouping them by file or theme
  to make the analysis easier to digest.
