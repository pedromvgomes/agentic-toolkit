package reviewloop

import "strings"

// StateBranch is the branch the ledger of every pr phase is kept on.
const StateBranch = "agtk-state"

const (
	stateDir  = "loops/"
	stateFile = "/pr.json"
)

// StatePath is the file of StateBranch that holds the ledger of branch's pr phase.
func StatePath(branch string) string { return stateDir + branch + stateFile }

// IsStatePath reports whether path is StatePath of some branch.
func IsStatePath(path string) bool {
	return strings.HasPrefix(path, stateDir) && strings.HasSuffix(path, stateFile)
}
