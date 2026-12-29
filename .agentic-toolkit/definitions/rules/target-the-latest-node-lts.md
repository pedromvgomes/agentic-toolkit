---
description: Target the latest Node LTS in every Node project of this repository.
---

# Target the latest Node LTS in every Node project

An older major, chosen to suit whatever a machine has installed, ties the project to a release that
leaves support sooner. A machine with an older Node or npm is upgraded instead.

## Applies to

`source/worker` and any other Node project here: `engines.node` in `package.json`, `.node-version`,
and the version named in the README and the repository instructions, which change together.

## Example

Good: `"node": ">=26"` with `.node-version` on a 26 release, while 26 is the latest LTS.

Bad: lowering `engines.node` to `>=22` because a cloud session ships Node 22.
