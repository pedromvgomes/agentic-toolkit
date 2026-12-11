---
name: updater-archive-name-mirrors-goreleaser
kind: invariant
description: Self-update names the release archive from selfupdate.AssetTemplate, which must match .goreleaser.yaml; a test now cross-checks the archive name and checksum asset.
anchors:
  - path: source/toolkit/internal/selfupdate/selfupdate.go
    blob: ca0024e92874
  - path: source/toolkit/internal/cli/tests/update_config_test.go
    blob: d8084bc8b708
  - path: .goreleaser.yaml
    blob: a75487245dc7
confidence: verified
---

`internal/updater` is gone. The coupling is `selfupdate.AssetTemplate = "{name}_{version}_{os}_{arch}.{ext}"`,
`AssetExt = "tar.gz"` and `ChecksumsAsset = "checksums.txt"` (`selfupdate/selfupdate.go:23-32`) against `.goreleaser.yaml`
`archives[0].name_template`/`formats` (`agtk_{{ .Version }}_{{ .Os }}_{{ .Arch }}`) and `checksum.name_template`.
`TestTheAssetTemplateNamesTheArchiveGoReleaserPublishes` (`cli/tests/update_config_test.go:243`) parses
`.goreleaser.yaml` and cross-checks it. Editing the template without the Go constants breaks `agtk update` for every
already-installed binary, and only after a release is published. The `v` subtlety lives in
[[version-ldflag-targets-a-library-symbol]]. Still unguarded and not re-read: `binary: agtk` and the `dir:`/`main:`
asymmetry (build relative to `source/toolkit`, `archives.files` relative to the repo root) in `.goreleaser.yaml`.
