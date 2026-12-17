# Releases are made by toleo and built from the update configuration

Status: accepted.

Supersedes `0030-a-release-is-the-merge-of-its-notes.md` and
`0035-a-release-is-dispatched-not-called.md`. Amends
`0034-release-checksums-are-signed-with-minisign.md`: the key, the `release` environment and the
committed public key are unchanged, and the signature is made by the ship stage rather than by
GoReleaser.

A version is released by merging the release pull request `toleo release` opens, and toleo tags
it, runs the build and ship stages and publishes the GitHub Release. Nobody pushes a tag and nobody
writes a notes file. The names the updater reads (archive, `checksums.txt`, `checksums.txt.minisig`)
and the installer's behaviour come from `selfupdate.Config` through the `go.vipengele.org/update`
library, so they are written once.

## The rules

- **One path to a tag.** `source/toolkit` is a toleo module with an empty `tag_prefix` and
  `distribution: assets`: its module path is the repository, not its directory, so the go command
  cannot resolve it and its releases are the archives. The notes are the changelog toleo generates
  from Conventional Commits, so a pull request title is release-note text.
- **The build stage runs GoReleaser.** `toleo-build.yml` runs it with `--skip=publish` in
  `source/toolkit`, at the release commit. `source/toolkit/.goreleaser.yaml` is a file the
  repository owns; a test renders `goreleaser.Render` from `selfupdate.Config` and requires every
  build, archive and checksum key it renders to equal the committed one, and requires no `signs`
  block. The archive holds the binary alone.
- **The ship stage signs.** `toleo-ship.yml` runs in the `release` environment, signs `checksums.txt`
  with `MINISIGN_KEY`, verifies the signature with `minisign.pub` and uploads
  `checksums.txt.minisig` to the draft Release, which toleo publishes only after ship succeeds.
- **`install.sh` is the library's render.** It stays at the repository root, where consumers fetch
  it, and a test compares it with `installscript.Render` byte for byte. Against the earlier script
  it drops `AGTK_OS` and `AGTK_ARCH`, installs to `~/.local/bin` unless `AGTK_INSTALL_DIR` is set,
  and verifies the checksum signature, which needs minisign or `AGTK_ALLOW_UNSIGNED=1`.
- **Completion is installed by the library** (`cli/spec/completioninstall`). It honours
  `XDG_DATA_HOME`, `XDG_CONFIG_HOME` and `HOMEBREW_PREFIX`, which the earlier installer ignored. On
  its first run the new binary removes the agtk-owned file at the earlier path when that differs
  from the library's target, and records that it did.

## Considered options

- **Keep the merge-the-notes flow and add toleo's tagging.** Two taggers claim one version: a notes
  file and a release pull request each decide what is released.
- **Build the archives in the workflow without GoReleaser.** The archive and checksum names would be
  written by hand in YAML again, with nothing checking them against what `update` reads.
- **A GoReleaser file generated whole.** The extra blocks (before hook, release mode, changelog)
  would live in generator code instead of YAML, for a byte comparison the key check already makes.

## Consequences

- ADR 0030's rejection of notes generated from commit history no longer holds: the review of a
  release is the review of the release pull request and of the pull request titles behind it.
- `docs/releases/` keeps its files as history and gains none.
