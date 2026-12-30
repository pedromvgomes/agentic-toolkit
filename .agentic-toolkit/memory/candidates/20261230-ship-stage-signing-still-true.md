---
about: "the ship stage signing claim holds; only the test's line pointer moved"
saw:
  - .github/workflows/toleo-ship.yml
  - .github/workflows/toleo.yml
  - source/toolkit/internal/cli/tests/release_signing_test.go
targets: ship-stage-signs-the-draft-releases-checksums
verdict: still-true
---

Re-read toleo-ship.yml: download (:103-121), sign (:127-153, empty-key guard :136-139), verify
(:157-175) and upload (:177-194) are as described, `environment: release` is at :56 and
`secrets: inherit` at toleo.yml:234. Nothing compares checksums.txt with the build artifact.
`TestToleoShip_SignsInTheReleaseEnvironmentAndVerifiesBeforeUploading` is at
release_signing_test.go:183, and checks workflow text only.
