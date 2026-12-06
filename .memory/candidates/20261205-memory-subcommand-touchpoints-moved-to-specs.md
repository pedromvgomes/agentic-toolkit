---
about: "Adding a memory subcommand: registration is a spec command in memory.go (newMemorySearchSpec etc.), not cobra NoArgs; an unknown subcommand, even with --help, exits 2 on a current binary"
saw:
  - source/toolkit/internal/cli/memory.go
  - source/toolkit/internal/cli/tests/spec_memory_commands_test.go
targets: new-memory-subcommand-touchpoints
verdict: unchecked
---
Touchpoint 1 is now-false as written: `newMemoryCmd`, `newMemorySearchCmd(env)` and `Args: cobra.NoArgs`
are gone. Registration is the `Commands:` list of `newMemorySpec` in `cli/memory.go:36-50`
(`newMemorySearchSpec(manifest)` etc.), and `agtk memory bogus --help` on this branch's `./bin/agtk` exits 2
with `unknown command` (observed), so a current binary rejects an unknown subcommand even with `--help`;
the "probe with --help exit status" remark only describes older binaries (see
help-probe-cannot-detect-a-missing-subcommand). Touchpoints 2-7 (permission grant in
`memory-permissions.yaml`, the three grant tests, docs, explorer rules, `lint` calls, search anchor
matching) were not re-read, and their line numbers have drifted (the note is stale on
`memory.go`, `AGENT.md`, `CONSUMER-GUIDE.md`). Observed: the `memory hits --help` probe on `./bin/agtk` answers
`unknown command "memory hits --help"`; not investigated why the `hits` group prefix is refused.
