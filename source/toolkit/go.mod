// The declared path is the repo, not this directory, so imports read
// …/agentic-toolkit/internal/… rather than repeating source/toolkit in every
// one. The cost is that the Go toolchain cannot fetch this module: it resolves
// a module in a subdirectory only when the declared path is the repo root plus
// that subdirectory. Nothing needs it to — agtk ships as a release archive with
// a self-updater, every package here is internal/, and a declared path ending
// in /source/toolkit would also force release tags to carry that prefix. What
// other programs import is a module of its own, in source/agentic-toolkit.
module github.com/pedromvgomes/agentic-toolkit

go 1.27.5

require (
	github.com/goccy/go-yaml v1.19.2
	github.com/pelletier/go-toml/v2 v2.4.3
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	go.pedromvgomes.dev/agentic-driver v0.11.0
	go.pedromvgomes.dev/agentic-toolkit v0.0.0-20270101055717-d19f4992cbf8
	go.vipengele.org/cli/core v0.8.0
	go.vipengele.org/cli/spec v0.4.3
	go.vipengele.org/config v0.2.2
	go.vipengele.org/update v0.2.5
	golang.org/x/mod v0.44.0
	golang.org/x/sys v0.51.0
	golang.org/x/term v0.49.0
	hatua.dev/go v0.2.0
	mvdan.cc/sh/v3 v3.15.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.1.0 // indirect
	go.vipengele.org/cli/state v0.1.2 // indirect
	go.vipengele.org/commons v0.6.0 // indirect
	go.vipengele.org/filelock v0.1.2 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.61.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)
