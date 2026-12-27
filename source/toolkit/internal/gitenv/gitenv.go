// Package gitenv names the environment variables that have git act on a
// repository other than the one it finds from its working directory.
package gitenv

import (
	"os"
	"slices"
	"strings"
)

// Locating is what `git rev-parse --local-env-vars` lists in any version, plus GIT_NAMESPACE,
// less GIT_CONFIG_COUNT and GIT_CONFIG_PARAMETERS: those carry settings, such
// as a user's authentication and URL rewrites, that hold for any repository.
// A hook exports some of these variables.
var Locating = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_CONFIG",
	"GIT_DIR",
	"GIT_GRAFT_FILE",
	"GIT_IMPLICIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_INTERNAL_SUPER_PREFIX",
	"GIT_NAMESPACE",
	"GIT_NO_REPLACE_OBJECTS",
	"GIT_OBJECT_DIRECTORY",
	"GIT_PREFIX",
	"GIT_REPLACE_REF_BASE",
	"GIT_SHALLOW_FILE",
	"GIT_WORK_TREE",
}

// Without returns environ, `name=value` entries as os.Environ gives them,
// without the Locating variables.
func Without(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(Locating, name)
	})
}

// Unset removes the Locating variables from this process. A test binary that
// runs git calls it before any test, so that `go test` from a hook leaves the
// developer's repository alone.
func Unset() {
	for _, name := range Locating {
		_ = os.Unsetenv(name)
	}
}
