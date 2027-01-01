# The Factory's rules are a Go module of their own

Supersedes `docs/adr/0077-agtk-rules-are-written-twice.md`.

The Factory's server is written in Go and has to answer what `agtk` answers, without starting
`agtk`.

## Decision

**The rules the server needs live once, in a second Go module in this repository**,
`go.pedromvgomes.dev/agentic-toolkit`, in `source/agentic-toolkit/`. go-vanity serves the path. The
code moves there from `agtk`'s module, and `agtk` imports it.

**toleo releases it beside `agtk`,** on its own version, with tags
`source/agentic-toolkit/vX.Y.Z`. `agtk` keeps plain `vX.Y.Z` tags. A release of the library is never
marked "Latest": `agtk update` and `install.sh` read that mark and accept only a plain version.

**`go.work` is committed,** so every build of `agtk`, in CI as on a machine, reads the library in the
tree with no set-up step, and a change to both modules needs no release between them.

**The library reads nothing of its own.** No environment variable, configuration file or stored
credential, no program started and nothing printed. The caller gives it its access to GitHub.

## Considered options

**One module, with `go.mod` moved to the repository root.** Rejected: no Go file sits at the root.

**One module under the vanity path, with a second tag on each release.** It keeps `agtk`'s internal
code private to one module. Rejected: toleo releases a repository's modules on their own versions,
and the library has callers that `agtk`'s version says nothing to.

## Consequences

- What the library and `agtk` share is public in the library, since Go lets no other module import
  an `internal/` package.
- Between releases, `agtk` may need library code its `go.mod` does not require yet, so it builds only
  with the workspace.
