---
about: "a second released artifact, such as an npm package, collides with release scaffolds and a test written for one Go module"
saw:
  - .toleo.yaml
  - .github/workflows/toleo-build.yml
  - .github/workflows/toleo-ship.yml
  - .claude/skills/toleo/SKILL.md
  - source/toolkit/internal/cli/tests/release_signing_test.go
---

toleo has no lockstep or grouped versions in its skill: modules version independently, and
`bump_on` names only a `go.mod` require (toleo/SKILL.md, "bump_on"). A commit counts only for the
innermost module directory holding the file, so a package outside `source/toolkit` that is not a
module of its own triggers no release.

Adding a second toleo module breaks more than the config:
- `release_signing_test.go:94` fails unless `.toleo.yaml` lists exactly one module.
- `toleo-build.yml` runs `go test` and goreleaser for whatever module it is called with, and
  refuses a tag that is not `vX.Y.Z` (the tag regex in the `stage` step).
- `toleo-ship.yml` refuses such a tag too, and signs `checksums.txt` for every module.
- A `typescript` module must belong to an npm, pnpm or yarn workspace; the repo has no root
  `package.json`.

The skill says the ship stage is where a registry publish goes (`toleo-ship.yml:4-5`, `:18-22`):
toleo publishes tags and GitHub Releases, and needs `id-token: write` in
`pipeline.stages.ship` for OIDC.
