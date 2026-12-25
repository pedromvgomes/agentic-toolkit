package provider

import "os"

// credentialVariables are the variables agtk's users keep a credential in that
// no model run needs. The ingest token's is usagetoken's to withhold, and the
// providers' own are kept from each other's runs by withoutOthers.
var credentialVariables = []string{
	"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN",
	"AGTK_SIGNING_KEY_B64",
}

// WithholdCredentials unsets the variables a model run must not inherit and
// returns a function that sets them again. A run reads text somebody else
// wrote, and what it answers can be posted, so a credential it can print is one
// that text can ask for.
//
// Limit: on Linux the environment this process started with stays in
// /proc/<pid>/environ. A scoped read grant refuses that path, and codex's
// default sandbox gives its commands a process namespace this process is not
// in; its use_legacy_landlock option gives up that namespace.
//
// It changes this process's environment, so nothing else may read those
// variables until the returned function has run.
func WithholdCredentials() (restore func()) {
	held := map[string]string{}
	for _, name := range credentialVariables {
		if value, set := os.LookupEnv(name); set {
			held[name] = value
			_ = os.Unsetenv(name)
		}
	}
	return func() {
		for name, value := range held {
			_ = os.Setenv(name, value)
		}
	}
}
