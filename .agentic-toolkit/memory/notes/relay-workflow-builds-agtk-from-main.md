---
name: relay-workflow-builds-agtk-from-main
kind: gotcha
description: The relay repository's workflow was seen building agtk from this repo's main branch, while ADR 0055 says it runs a released agtk, so an unreleased change here may already be live in the relay.
anchors:
  - path: docs/adr/0055-the-factory-finishes-a-pull-request-apart-from-the-session-that-wrote-it.md
    blob: 23cc337284b5
  - path: source/toolkit/internal/relay/relay.go
    blob: adceaece2320
confidence: suspect
---

ADR 0055 (`docs/adr/0055-the-factory-finishes-a-pull-request-apart-from-the-session-that-wrote-it.md:27`)
says the Relay runs a released `agtk`. The relay repository's `.github/workflows/relay.yml`
(the file named at `source/toolkit/internal/relay/relay.go:45`), read through the GitHub API on
2026-12-22, set `AGTK_REF: main` and ran `make install`. Its `action` input was a choice of `run` and
`approve`, matching `relay.go:56-57`, so a new action needs a change there too.

Suspect: the workflow lives in another repository, nothing here can check it, and this rests on one
reading. Read the workflow again before relying on either version. See
[[relay-run-discovery-has-two-paths]].
