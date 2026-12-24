---
name: ship-stage-signs-the-draft-releases-checksums
kind: gotcha
description: "The ship stage signs whatever checksums.txt is attached to the draft Release, never comparing it with the build artifact, and its key resolves only through the release environment plus secrets: inherit."
anchors:
  - path: .github/workflows/toleo-ship.yml
    blob: dbd484d51b21
  - path: .github/workflows/toleo.yml
    blob: 732dc04c39e9
  - path: source/toolkit/internal/cli/tests/release_signing_test.go
    blob: f172ed814a0f
confidence: verified
---

`.github/workflows/toleo-ship.yml` downloads each draft Release's `checksums.txt` (`:103-121`), signs
it (`:127-153`), verifies the signature against the embedded public key (`:157-175`) and uploads the
`.minisig` (`:177-194`). Nothing compares the file with what the build stage produced, so a token
with `contents: write` that replaces a draft's assets between the tag and ship stages gets its own
file signed.

`MINISIGN_KEY` is a secret of the `release` environment. It reads empty unless the job declares
`environment: release` (`toleo-ship.yml:56`) and the caller passes `secrets: inherit`
(`.github/workflows/toleo.yml:234`); the sign step refuses an empty key first (`:136-139`).
`TestToleoShip_SignsInTheReleaseEnvironmentAndVerifiesBeforeUploading`
(`source/toolkit/internal/cli/tests/release_signing_test.go:183`) checks the workflow text only:
whether the secret resolves is seen only at a real release.
