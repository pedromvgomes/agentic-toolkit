---
about: "lydite jobs have no toleo, so the Go components' setup builds it from a pinned commit, which does not follow the latest release CI installs"
saw:
  - .lydite/components.yml
  - .github/actions/toleo/action.yml
---

Both Go components in `.lydite/components.yml` run `toleo init` in `setup`, with
`setup_before_scan: true`; without toleo on PATH they fetch it at a fixed commit SHA and build it.
`.github/actions/toleo/action.yml` installs the latest release.
