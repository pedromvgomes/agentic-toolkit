---
about: "lydite's semgrep blocks an .npmrc without min-release-age, and npm older than 11.10.0 ignores that setting"
saw:
  - source/worker/.npmrc
  - source/worker/package.json
---

semgrep's `npm-missing-minimum-release-age` rule blocks `source/worker/.npmrc` without
`min-release-age`. npm 11.9.0 warns `Unknown project config` and installs anyway, while 11.10.0 enforces
it, so `package.json` `engines.npm` is `>=11.10.0` and `.npmrc` sets `engine-strict=true`.
