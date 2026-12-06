---
about: "Self-update archive naming now lives in selfupdate.AssetTemplate and a test cross-checks it against .goreleaser.yaml; the updater package and its nothing-guards-this claim are gone"
saw:
  - source/toolkit/internal/selfupdate/selfupdate.go
  - source/toolkit/internal/cli/tests/update_config_test.go
  - .goreleaser.yaml
targets: updater-archive-name-mirrors-goreleaser
verdict: now-false
---
`internal/updater` is deleted. The coupling is `selfupdate.AssetTemplate = "{name}_{version}_{os}_{arch}.{ext}"`,
`AssetExt = "tar.gz"`, `ChecksumsAsset = "checksums.txt"` (`selfupdate/selfupdate.go:23-32`) against
`.goreleaser.yaml` `archives[0].name_template`/`formats` and `checksum.name_template`. Unlike before,
`TestTheAssetTemplateNamesTheArchiveGoReleaserPublishes` (`cli/tests/update_config_test.go:243`) parses
`.goreleaser.yaml` and cross-checks it, so "nothing guards this" is false. The `v` prefix subtlety remains
but moved: goreleaser `{{ .Version }}` is bare in the archive name while the ldflag is stamped as
`v{{ .Version }}` (`.goreleaser.yaml:26`), and `selfupdate.ReleaseVersion` normalises a bare version
(`selfupdate.go:57-62`). Remaining unguarded: `binary: agtk` and the `dir:`/`main:` asymmetry in
`.goreleaser.yaml` (not re-read).
