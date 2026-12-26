---
name: catalog-only-changes-get-no-release-note
kind: gotcha
description: A commit touching only .agentic-toolkit/catalog triggers no release and appears in no changelog, even when breaking, because toleo's one module is source/toolkit.
anchors:
  - path: .toleo.yaml
    blob: 49086f3fc8d2
  - path: .claude/skills/toleo/SKILL.md
    blob: f29402d0debb
confidence: verified
---

`.toleo.yaml:7-11` lists one module, `source/toolkit`, and a commit counts only for modules whose
files it touches (`.claude/skills/toleo/SKILL.md:48`). Example: `ecbe3a0` (#486, a `feat`) changed
only `.agentic-toolkit/catalog/instructions/write-less-code.md`, and
`grep '#486' source/toolkit/CHANGELOG.md` finds nothing although v0.35.0 was cut after it.

So a `!` on a catalog-only removal warns no consumer: they get the catalog at the next tag cut for
other reasons. Announce it some other way.

A `BREAKING CHANGE:` footer written in a pull request body does not reach toleo either: it counts
only when the squash message includes the body (`toleo/SKILL.md:49-50`), and squash commits here
carry the title only (`git log -1 --format=%b ecbe3a0` is empty). Use `!` in the title. What removing
a stack does to consumers is in [[deleting-a-shared-stack-breaks-only-live-resolves]].
