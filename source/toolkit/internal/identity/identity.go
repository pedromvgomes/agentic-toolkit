// Package identity is agtk's identity as the command-line libraries know a
// tool: the binary's name, the repository its releases are published from, the
// prefix of its environment variables and the directory it owns under the
// configuration, state and cache roots.
package identity

import "go.vipengele.org/cli/spec"

// Agtk returns agtk's identity. A value rather than a package variable, so no
// caller can change the identity another caller reads.
//
// DirName is the directory agtk's user configuration and update state already
// live in, so a file a user wrote there is still the one agtk reads.
func Agtk() spec.Identity {
	return spec.Identity{
		Name:      "agtk",
		Owner:     "pedromvgomes",
		Repo:      "agentic-toolkit",
		EnvPrefix: "AGTK",
		DirName:   "agentic-toolkit",
	}
}
