---
about: "stacking backlog-item pull requests breaks closing, review base, done-ness and staleness flagging"
saw:
  - .agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md
  - .agentic-toolkit/catalog/skills/review-implementation/SKILL.md
  - source/toolkit/internal/backlog/closes.go
  - source/toolkit/internal/backlog/list.go
  - source/toolkit/internal/cli/codereview.go
  - .agentic-toolkit/catalog/agents/wrap-session-reviewer/AGENT.md
---

Read while planning a stacked feature loop (2026-12-25).

- A predecessor is done only when closed as completed (`list.go` `done`), so an open PR leaves the next slice blocked.
- `closes.go` `onlyOpenChild` adds the Feature's Closes line only when the item is the sole open sub-issue, which never holds while lower stacked PRs are open.
- `review-implementation` passes `--base` and `--rules-base` only when its caller names them; without them `resolveTarget` (`cli/codereview.go`) uses `review.DetectBase` (origin/HEAD first), so a stacked branch is reviewed with the lower branches' commits. `implement-backlog-item` does not pass a rules base.
- `wrap-session-reviewer` `branch_commits` computes its merge base against the default branch.
- `detail-backlog-item` forbids a `Source:` naming an earlier slice's branch; `implement-backlog-item` step 4 takes the base from that line only.
- Step 10 flags a direct dependent `agtk:needs-info` only when the finished work contradicts what it rests on; verify then refuses it.
