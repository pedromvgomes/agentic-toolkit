---
name: lydite-excludes-keep-the-source-scans
kind: gotcha
description: "lydite excludes drop only per-component checks: semgrep and gitleaks still scan excluded paths, and an undeclared npm component gets no licence check."
anchors:
  - path: .lydite/components.yml
    blob: 21421f9e4086
  - path: .lydite/config.yml
    blob: 5d40d2785105
confidence: suspect
---

Reported from runs of lydite v0.8.0 `scan` with `source/worker/**` under `excludes`, not re-run by the
curator: semgrep and gitleaks still ran over it (a planted `eval` and a planted token failed the scan),
but no `licence(worker)` or `biome(worker)` row was emitted, so a disallowed licence passed. Declaring a
component (`.lydite/components.yml:19-20`) adds those rows. Even then lydite reported nothing for a
vulnerable npm package. The licence allow list (`.lydite/config.yml:1`) is repository-wide.
