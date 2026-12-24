---
about: "a claude.ai cloud session can hold GH_TOKEN and GITHUB_TOKEN; ADR 0028 and implement-backlog-item's stopping.md say it holds none, so GraphQL refusal is what stops verify there"
saw:
  - docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md
  - .agentic-toolkit/catalog/skills/implement-backlog-item/references/stopping.md
---

`env | cut -d= -f1` in a cloud session (AGTK_CLOUD set) on 2026-12-24 listed `GH_TOKEN` and
`GITHUB_TOKEN`. ADR 0028 "Consequences" and `stopping.md` "Verify refusals" say a cloud session
holds no token. Depends on how the environment is configured; only one environment was looked at.
