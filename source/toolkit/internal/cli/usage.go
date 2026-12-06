package cli

import (
	"go.vipengele.org/cli/spec"
)

const usageSummary = "Token-usage collection"

// newUsageSpec is the usage group. It runs nothing itself.
func newUsageSpec() *spec.Command {
	return &spec.Command{
		Name:     "usage",
		Summary:  usageSummary,
		Commands: []*spec.Command{newUsageAccountSpec()},
	}
}
