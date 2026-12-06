package cli

import "go.vipengele.org/cli/spec"

// newBumpSpec is the bump group. It runs nothing itself: bare `agtk bump`
// prints its help, and a word naming no subcommand is a usage error.
func newBumpSpec() *spec.Command {
	return &spec.Command{
		Name:     "bump",
		Summary:  "Find the pins that have a newer eligible version",
		Commands: []*spec.Command{newBumpCheckSpec()},
	}
}
