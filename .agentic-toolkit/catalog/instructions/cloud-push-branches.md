---
description: |
  Permits a cloud session to push to the branches the feature flow writes, besides the branch the
  session was assigned.
---

## Pushing from a cloud session

The branch a cloud session is assigned is the default for work that names no branch. The
maintainer gives explicit permission to push to these branches too, without asking:

- a backlog item's branch, `feat/backlog-<number>-*`, as the skill names it or the item's
  progress comment records it. In a stacked run (`--stack-on`), which rebases that branch, a
  skill's `--force-with-lease` push to it is included.
- `agtk-state`, where the review loop keeps its ledger.
- `mockups`, where a Feature's mockups are published.

This permits no other force-push and no push to the default branch.
