---
about: "a module declared github.com/pedromvgomes/agentic-toolkit/source/X with tags source/X/vN resolves beside the toolkit's root-path module, and Go's internal/ rule would not stop it importing toolkit internals inside the workspace"
saw:
  - source/toolkit/go.mod
---

Experiment with go1.27.5 and a local repo served by git insteadOf, mirroring both module paths:
`go get <root>/source/lib@v0.1.0` from a fresh consumer resolved, with tags `v0.37.0` and
`source/lib/v0.1.0` both present; the root-path module built against it in a go.work and with a
require under GOWORK=off.
Inferred from Go's path-based internal rule, not tried: the library's path sits below the root path,
so it may import `<root>/internal/...` in a workspace, which an outside consumer could not resolve.
