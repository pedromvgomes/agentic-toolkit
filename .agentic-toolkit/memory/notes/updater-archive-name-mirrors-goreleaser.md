---
name: updater-archive-name-mirrors-goreleaser
kind: invariant
description: Self-update names the release archive from selfupdate.AssetTemplate, which must match source/toolkit/.goreleaser.yaml; a test compares the file with what the update library renders.
anchors:
  - path: source/toolkit/internal/selfupdate/selfupdate.go
    blob: c29c52d18d48
  - path: source/toolkit/internal/cli/tests/goreleaser_render_test.go
    blob: 8b175d114f49
  - path: source/toolkit/.goreleaser.yaml
    blob: a25ddd57bc54
confidence: verified
---

The coupling is `selfupdate.AssetTemplate = "{name}_{version}_{os}_{arch}.{ext}"`, `AssetExt = "tar.gz"` and
`ChecksumsAsset = "checksums.txt"` (`selfupdate/selfupdate.go:27-34`) against `source/toolkit/.goreleaser.yaml`
`archives[0].name_template`/`formats` (`:37-39`) and `checksum.name_template` (`:42`). The file moved from the repo root
into the module directory.

`TestGoreleaserBuildsWhatTheUpdaterSelects` (`cli/tests/goreleaser_render_test.go:25`) renders a config with
`go.vipengele.org/update/goreleaser` from `selfupdate.Config` and compares `version`, `project_name`, `archives`,
`checksum` and every key of the single build, so the binary name, `main` and ldflags are guarded too. It also refuses a
`signs` block: the release signs `checksums.txt` itself. Changing the asset name on both sides still passes that test and
breaks `agtk update` for every already-installed binary, only once a release is published. The `v` subtlety lives in
[[version-ldflag-targets-a-library-symbol]].
