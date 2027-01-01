---
about: "make install builds agtk from go.mod alone, so a library package agtk imports before it is released breaks it, and anything that installs from a clone"
saw:
  - Makefile
  - source/toolkit/go.mod
  - source/toolkit/internal/cli/backlog.go
---

The `install` target in `Makefile` has no `go.work` prerequisite, so on a plain clone Go takes the
library version `source/toolkit/go.mod` requires. A workflow that clones and runs `make install`
fails for the whole window; installing a release does not. `toleo init` first closes it.
A `mktemp -d` workspace inside the recipe was tried and dropped at the owner's choice.
