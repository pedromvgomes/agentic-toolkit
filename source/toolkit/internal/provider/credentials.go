package provider

import "os"

// credentialVariables are the variables agtk reaches GitHub or signs with. No
// model run needs one. The ingest token's is usagetoken's to withhold.
var credentialVariables = []string{
	"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN",
	"AGTK_SIGNING_KEY_B64", "AGTK_CODE_REVIEW_RELAY",
}

// WithholdCredentials unsets the variables a model run must not inherit. A run
// reads text somebody else wrote, and what it answers can be posted, so a
// credential it can print is one that text can ask for.
//
// It is for good, so a command reads what it needs of them before it starts a
// run: a pull request is resolved and a relay route holds its own token by then.
//
// Limit: on Linux the environment this process started with stays in
// /proc/<pid>/environ. A scoped read grant refuses that path, and codex's
// default sandbox gives its commands a process namespace this process is not
// in; its use_legacy_landlock option gives up that namespace.
func WithholdCredentials() {
	for _, name := range credentialVariables {
		_ = os.Unsetenv(name)
	}
}
