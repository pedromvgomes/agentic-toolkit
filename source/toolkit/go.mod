// The declared path is the repo, not this directory, so imports read
// …/agentic-toolkit/internal/… rather than repeating source/toolkit in every
// one. The cost is that the Go toolchain cannot fetch this module: it resolves
// a module in a subdirectory only when the declared path is the repo root plus
// that subdirectory. Nothing needs it to — agtk ships as a release archive with
// a self-updater, every package here is internal/, and a declared path ending
// in /source/toolkit would also force release tags to carry that prefix.
module github.com/pedromvgomes/agentic-toolkit

go 1.27.4

require (
	github.com/goccy/go-yaml v1.19.2
	github.com/pedromvgomes/agentic-driver v0.10.1
	github.com/pelletier/go-toml/v2 v2.4.3
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	go.vipengele.org/cli/core v0.4.0
	go.vipengele.org/cli/spec v0.3.0
	go.vipengele.org/config v0.2.0
	go.vipengele.org/update v0.2.0
	golang.org/x/mod v0.43.0
	golang.org/x/sys v0.50.0
	golang.org/x/term v0.48.0
	hatua.dev/go v0.1.1
	mvdan.cc/sh/v3 v3.14.1
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.1.0 // indirect
	go.vipengele.org/cli/state v0.1.0 // indirect
	go.vipengele.org/commons v0.1.0 // indirect
	go.vipengele.org/filelock v0.1.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.58.1-0.20261009181718-2f1f834330b2 // indirect
	golang.org/x/text v0.43.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)
