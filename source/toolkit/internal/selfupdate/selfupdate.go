// Package selfupdate describes agtk's releases to the update library: where
// they are published, what their assets are named, the key their checksums are
// signed with, and where the update state is kept.
package selfupdate

import (
	_ "embed"
	"regexp"
	"strings"

	"go.vipengele.org/cli/spec/paths"
	"go.vipengele.org/update"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
)

// publicKey is the minisign public key every release's checksums.txt is
// signed with. An update whose checksums carry no signature by it is refused.
//
//go:embed minisign.pub
var publicKey string

// AssetTemplate names a release's archive for a platform. It must name the
// file source/toolkit/.goreleaser.yaml's archive name_template does, or no release has an
// asset the updater finds.
const AssetTemplate = "{name}_{version}_{os}_{arch}.{ext}"

// AssetExt is the archive format every release publishes, on every platform.
const AssetExt = "tar.gz"

// ChecksumsAsset is the release's checksums file. Its signature is the same
// name followed by ".minisig".
const ChecksumsAsset = "checksums.txt"

// PublicKey returns the text of the embedded minisign.pub.
func PublicKey() string { return publicKey }

// Config returns the update configuration of the agtk binary whose version is
// current. Every directory follows the XDG layout on every operating system, as
// the App's do.
func Config(current string) update.Config {
	return update.Config{
		Identity:       identity.Agtk(),
		AssetTemplate:  AssetTemplate,
		AssetExt:       AssetExt,
		ChecksumsAsset: ChecksumsAsset,
		TrustedKeys:    []string{publicKey},
		PathsLayout:    paths.LayoutXDG,
		Version:        ReleaseVersion(current),
	}
}

// ReleaseVersion returns v as the update library compares versions: with a
// leading "v". A release build is stamped with the bare version the archive
// is named by, such as 1.2.3 or 1.2.3-rc.1, which the library would otherwise
// take for a development build and never update. A stamp that is not a version
// (a commit hash, with or without "-dirty") is a development build and is
// returned as "dev", which the library never checks for an update. A
// v-prefixed stamp is a release tag and is returned as given, unless it carries
// a git-describe suffix ("-3-gabc1234", "-dirty"): that is a build past or off
// a tag, which the library would rank below the tag and replace, so it is "dev".
func ReleaseVersion(v string) string {
	switch {
	case strings.HasPrefix(v, "v") && describeSuffix.MatchString(v):
		return "dev"
	case v == "" || v == "dev" || strings.HasPrefix(v, "v"):
		return v
	case bareSemver.MatchString(v):
		return "v" + v
	default:
		return "dev"
	}
}

// describeSuffix matches the tail `git describe --tags --always --dirty` adds
// to a tag: a commit count and abbreviated hash, a "-dirty" mark, or both.
var describeSuffix = regexp.MustCompile(`(-\d+-g[0-9a-f]+(-dirty)?|-dirty)$`)

// bareSemver matches a version without its "v": three numeric fields and an
// optional pre-release.
var bareSemver = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// ApplyAutoUpdate sets the background check of cfg from the user's
// auto_update preferences.
func ApplyAutoUpdate(cfg *update.Config, a config.AutoUpdate) {
	cfg.DisableCheck = !a.Enabled
	cfg.CheckInterval = a.CheckInterval
}
