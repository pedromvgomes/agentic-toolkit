---
about: "a commit touching only .agentic-toolkit/catalog releases nothing and appears in no changelog, breaking or not"
saw:
  - .toleo.yaml
  - source/toolkit/CHANGELOG.md
  - .claude/skills/toleo/SKILL.md
---

`.toleo.yaml` lists one module, `source/toolkit`. The toleo skill states that a commit counts for a module only when
it touches its files. `ecbe3a0` (`feat(instructions): ...` #486) touches no `source/` file and
`grep -c '#486' source/toolkit/CHANGELOG.md` is 0. So a `!` on a catalog-only removal reaches no release notes; consumers
get the catalog at the next tag cut for other reasons.

Squash commits on main carry the title only (`git log --format=%b` is empty for the feature commits since `9c95b66`), so a
`BREAKING CHANGE:` footer written in a PR body does not reach toleo; use `!` in the title.
