# Release checksums are signed with minisign

Status: accepted. Amended by ADR-0059.

Every release publishes `checksums.txt.minisig`, a minisign signature over `checksums.txt`, next to
the archives and `checksums.txt` itself. The public key is committed at
`source/toolkit/internal/selfupdate/minisign.pub`. Archive names, the `checksums.txt` name and the
archive formats are unchanged, so an installed agtk that does not look for a signature keeps
updating.

## The rules

- **What is signed.** goreleaser signs `checksums.txt` (`signs:` with `artifacts: checksum`) while it
  creates the release, so the signature is part of the release from the moment it is public. There is
  no draft and no later upload.
- **Where the key lives.** `MINISIGN_KEY` is a secret of the `release` environment, which admits
  `main` alone. Only `signing-key` and `release` are in that environment; `verify`, which runs
  `make check` and the tests, and `tag`, which runs no project code, hold no secret.
- **The key matches the committed public key.** `signing-key` signs a probe with the secret and
  verifies it with `minisign.pub`, read at the commit the run started on (the head of `main`), not at
  a tag's commit, so one public key is the trust anchor for every run. `tag` and `release` need it,
  and `release` also requires its result to be `success` in its own condition, so a mismatch stops a
  release before a tag exists and stops a finish before anything is built. A `dry_run` runs
  `signing-key` and nothing after it.
- **The key is written outside the work tree** in each of the two jobs that hold it and deleted when
  that job ends, so goreleaser's dirty-tree check never sees it and it never reaches a command line
  or the log.
- **Tools are pinned by digest.** minisign and goreleaser are downloaded as release assets and
  checked against a digest committed in the workflow, because goreleaser runs while the key is on disk.
- **A signing failure leaves a tag and no GitHub Release,** which is the state a sweep already
  finishes, and a `finish` run signs like a `release` run. That recovers a transient failure. A
  `signs:` configuration that fails every time is rebuilt from the tag's own commit on every sweep,
  so the configuration is rehearsed with a throwaway key before it reaches `main`.
- **`dry_run`** runs `verify` and `signing-key`, and nothing that tags or publishes.

## Considered options

- **Signing in a job of its own, after a draft release.** It would keep every line of repository
  code away from the key. It needs goreleaser to publish a draft, a job that uploads and un-drafts,
  and a sweep that treats a draft as unfinished. That is a second recovery state for the one failure
  the existing sweep already handles.
- **Signing after a public release.** A signing failure would leave a public release without a
  signature that no sweep retries, since a sweep finishes only a tag with no GitHub Release.
- **Signed tags.** ADR 0030 rejects them: the signature would say only that CI ran. A signed
  `checksums.txt` says that the holder of the key published those bytes, which the tag cannot.

## Consequences

- **The build runs with the key on disk.** goreleaser compiles the module and runs its `go mod tidy`
  hook in the job that holds the key. The tests and `make check` never do. The pinned tools and the
  key's location are what bound that exposure; a release job that grew other repository code would
  widen it.
- **A signing key is a publication credential the repository now holds,** which is the cost ADR 0030
  declined for tags. It is accepted because the environment admits `main` alone, and a release is
  already the merge of reviewed notes.
- **A key that does not match `minisign.pub` blocks every release** until the secret or the public
  key is corrected. Rotating the key means committing the new `minisign.pub` and replacing the
  secret together.
- **The pins are bumped by hand.** Nothing updates a downloaded-and-checked tool the way
  Dependabot updates an action.
- **A required reviewer on the `release` environment** would make two jobs wait for approval, and a
  `dry_run` would create a deployment record.
- **`agtk update` verifies the signature with the key embedded in the running binary,** and
  `install.sh` does not check it. A rotation therefore leaves every binary that carries the old key
  unable to self-update: it rejects releases signed with the new one, and its holder reinstalls.
