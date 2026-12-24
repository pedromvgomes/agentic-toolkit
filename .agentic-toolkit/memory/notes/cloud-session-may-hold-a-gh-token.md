---
name: cloud-session-may-hold-a-gh-token
kind: gotcha
description: ADR 0028 and implement-backlog-item say a claude.ai cloud session holds no GitHub token, but one was seen with GH_TOKEN and GITHUB_TOKEN set, so do not rely on a missing token to stop anything there.
anchors:
  - path: docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md
    blob: 4fcc80e160d4
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/references/stopping.md
    blob: 776e50f801f1
confidence: suspect
---

`docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md:121` and
`.agentic-toolkit/catalog/skills/implement-backlog-item/references/stopping.md:9` both say a cloud
session holds no token. On 2026-12-24 the environment of one cloud session (`AGTK_CLOUD` set) listed
both `GH_TOKEN` and `GITHUB_TOKEN` by name.

If that is usual, the thing left to stop `agtk backlog verify` there is the other reason
`stopping.md:9` gives, the proxy refusing GitHub's GraphQL API.

Suspect: one environment, looked at once; whether the variables are set depends on how the
environment is configured, and whether they held a usable token was not recorded.
