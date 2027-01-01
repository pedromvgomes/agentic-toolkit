// Package ledgerdoc names the library's readers of a decoded ledger value for
// reviewpost.
package ledgerdoc

import "go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"

var (
	AsInt     = ledgerdoc.AsInt
	AsList    = ledgerdoc.AsList
	AsString  = ledgerdoc.AsString
	AsStrings = ledgerdoc.AsStrings
	Prefix    = ledgerdoc.Prefix
	Truthy    = ledgerdoc.Truthy
)
