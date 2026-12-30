---
name: npm-release-age-needs-a-new-npm
kind: rationale
description: The Worker pins npm >=11.10.0 with engine-strict because older npm ignores min-release-age, which lydite's semgrep requires in .npmrc.
anchors:
  - path: source/worker/.npmrc
    blob: 97975ee366d1
  - path: source/worker/package.json
    blob: a8d5874d15db
confidence: suspect
---

`source/worker/.npmrc:3-4` sets `min-release-age=7` and `engine-strict=true`, and
`source/worker/package.json:7` requires `npm >=11.10.0`.

The reasons were reported and not re-run by the curator: semgrep's `npm-missing-minimum-release-age`
rule blocks an `.npmrc` without the setting, and npm 11.9.0 warns `Unknown project config` and installs
anyway, while 11.10.0 enforces it.
