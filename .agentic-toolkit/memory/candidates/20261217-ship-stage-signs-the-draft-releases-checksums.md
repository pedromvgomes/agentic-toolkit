---
about: "The ship stage signs the checksums.txt attached to the draft Release, not the build artifact, and resolves MINISIGN_KEY only through the release environment and secrets: inherit"
saw:
  - .github/workflows/toleo-ship.yml
  - .toleo.yaml
  - source/toolkit/internal/cli/tests/release_signing_test.go
---

`toleo-ship.yml` runs in the `release` environment, downloads each draft Release's `checksums.txt`, signs it, verifies the signature against `source/toolkit/internal/selfupdate/minisign.pub` and only then uploads the `.minisig`. A token with `contents: write` that replaces a draft's assets between the tag and ship stages gets that file signed; the build artifact is not compared. The secret reads empty unless the job declares `environment: release` and `toleo.yml` passes `secrets: inherit`, so the sign step fails on an empty key before writing any key file. `release_signing_test.go` asserts the environment, the empty-key guard and the order sign, verify, upload. Whether the secret resolves in the called workflow is only provable at a real release.
