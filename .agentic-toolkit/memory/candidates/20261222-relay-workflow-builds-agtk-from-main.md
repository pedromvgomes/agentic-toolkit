---
about: "the relay repository's workflow builds agtk from the toolkit's main branch, not from a release, and lists its actions as a choice input"
saw:
  - docs/adr/0055-the-factory-finishes-a-pull-request-apart-from-the-session-that-wrote-it.md
  - source/toolkit/internal/relay/relay.go
---

Read on 2026-12-22 with `gh api repos/pedromvgomes/agentic-toolkit-code-review-relay/contents/.github/workflows/relay.yml`:
`AGTK_REF: main` then `make install`; `action` is `type: choice` with `run`, `approve`;
`run` pipes the payload to `agtk code-review post`. ADR 0055 says the relay runs a released agtk,
which does not match the workflow. Nothing in this repo can check it.
