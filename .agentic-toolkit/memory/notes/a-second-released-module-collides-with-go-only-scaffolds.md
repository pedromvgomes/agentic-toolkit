---
name: a-second-released-module-collides-with-go-only-scaffolds
kind: gotcha
description: Releasing a second artifact, such as an npm package, breaks the release workflows and a test written for exactly one Go module.
anchors:
  - path: .toleo.yaml
    blob: 49086f3fc8d2
  - path: .github/workflows/toleo-build.yml
    blob: 40068f5abd8b
  - path: .github/workflows/toleo-ship.yml
    blob: dbd484d51b21
  - path: source/toolkit/internal/cli/tests/release_signing_test.go
    blob: 2153a95d0391
confidence: verified
---

- `source/toolkit/internal/cli/tests/release_signing_test.go:93-97` fails unless `.toleo.yaml` lists
  exactly one module, `source/toolkit`.
- `.github/workflows/toleo-build.yml` runs goreleaser in `source/toolkit` for whatever tag it is handed
  (`:182`) and refuses a tag that is not `vX.Y.Z` (`:152`).
- `toleo-ship.yml` refuses such a tag too (`:65`), and signs `checksums.txt` for every release.
- A commit counts only for the innermost module directory holding the file
  (`.claude/skills/toleo/SKILL.md:49`), so a package outside `source/toolkit` that is not a module of
  its own triggers no release.

The ship stage is where a registry publish goes (`toleo-ship.yml:4-5`). Another consequence of a second
module: [[a-second-toleo-module-can-take-github-latest]].
