---
about: "An agtk that predates the namespace layout reads a repo whose store moved to .agentic-toolkit/memory as an empty store, so a pin bump needs the binary updated first"
saw:
  - source/toolkit/internal/memory/types.go
  - source/toolkit/internal/memory/store.go
  - .gt.yaml
---

`memory.DefaultRoot` in `source/toolkit/internal/memory/types.go` is `.agentic-toolkit/memory`. A binary built before that default reports `notes: 0` for a repo whose store lives there, because it looks in `.memory/`. The failure is silent: `agtk memory stats` exits 0. `.gt.yaml` installs the released binary on a machine, so a repo that moves its store ships a release (`docs/releases/v0.30.0.md`) before its own `main` carries the moved tree. `CheckLegacyRoot` in `source/toolkit/internal/memory/store.go` refuses the old roots only for a binary that has the list `LegacyDefaultRoots`.
