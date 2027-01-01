# An unstacked item branch is brought up to its source by a merge

An item's branch that is behind its source takes the source in by a merge commit, both before the pull
request exists and after. Every pushed commit stays, so the push is an ordinary one and needs no
permission an unattended session may lack: auto mode blocks a force push, and neither a repository's
instructions nor a rule a stack ships reliably lifts that.

A stacked item (`--stack-on`) is rebased and pushed with a pinned lease, because a stack merges only
while each branch continues the one below (ADR 0069). Auto mode can block that push, and the run stops.

## Considered

- **Rebasing every item branch.** Gives a linear history, and needs the force push.
- **A permission rule for the force push.** A wildcard over `git push --force-with-lease=*` also
  matches a push of any other ref, and `autoMode` settings are not read from a repository.

## Consequences

A repository that merges pull requests by rebase only may refuse a branch holding a merge commit, and
the run stops for a person. A later local review pass that follows a merge reads the whole branch.
