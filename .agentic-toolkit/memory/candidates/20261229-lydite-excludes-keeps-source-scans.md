---
about: "lydite excludes drop only the per-component checks: semgrep and gitleaks still scan excluded paths, and npm packages get no advisory check either way"
saw:
  - .lydite/components.yml
  - .lydite/config.yml
---

With `source/worker/**` under `excludes`, lydite v0.8.0 `scan` still ran semgrep and gitleaks over it (a
planted `eval` and a planted token failed the scan) and emitted no `licence(worker)` or `biome(worker)`
row, so a disallowed licence passed. Declaring a component in `.lydite/components.yml` adds those rows.
lydite v0.8.0 reported nothing for a vulnerable npm package with the component declared. The licence
allow list in `.lydite/config.yml` is repository-wide.
