---
about: "No agtk command answers 'may this PR merge unattended'; the pieces exist in prwait JSON and the merge-dependabot skill, but nothing checks a PR's files for docs/releases"
saw:
  - source/toolkit/internal/cli/prwait.go
  - definitions/skills/merge-dependabot/SKILL.md
  - definitions/skills/merge-dependabot/references/merge.md
  - definitions/skills/implement-backlog-item/SKILL.md
  - .github/workflows/auto-release.yml
  - docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md
  - docs/adr/0032-the-backlog-has-three-levels-told-apart-by-labels.md
---

Found while answering a design question about a Factory intake step and a merge gate.

- The tool is spelled `lydite` everywhere (`grep -rIn lyddite` -> 0 hits in tree). It is an external
  mutation/referral CI tool from the gt reusable workflows (`.github/workflows/lydite-clearance.yml`,
  `.lydite/`). `/lydite clear` is a PR comment by someone with push access that unblocks the pending
  `lydite/referral` status.
- Only `merge-dependabot` (SKILL.md section 7) ever posts `/lydite clear`, for dependabot PRs only;
  `implement-backlog-item` (SKILL.md ~line 629, 721) never clears or merges.
- `agtk pr wait --json` carries `referral_pending`, `waiting_threads`, `answered_unresolved`, `failing`,
  `pending` (`cli/prwait.go:98-112`). It does not read mergeability, review decision or changed files.
- Nothing in agtk lists a PR's files. The only file-list reads are `gh api repos/$repo/pulls/$n/files`
  in `merge-dependabot/references/triage.md:20`. A "touches docs/releases/" check would be new; the
  release trigger is `auto-release.yml` on push to main plus `.github/scripts/release/pending.sh`.
- Feature-level queue/blocked: no `implement-feature` skill or label exists (`grep -rIn implement-feature` -> 0).
  `agtk backlog verify` refuses `agtk:feature` as `not-a-backlog-item` (ADR 0032). Blocked is two things:
  GitHub native blocked-by links (read by `backlog list` as `predecessors`/`predecessors_done`) and the
  advisory `agtk:blocked` label the Factory is meant to clear.
- The Factory itself is a separate repo (`agentic-toolkit-factory`, ADR 0028); nothing of it is in this tree.
