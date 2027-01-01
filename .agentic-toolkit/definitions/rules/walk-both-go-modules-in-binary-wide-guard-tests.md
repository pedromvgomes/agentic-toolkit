---
description: A guard test over all the Go code agtk ships walks both modules, through walkShippedGo or source/toolkit plus libraryDir.
---

# Walk both Go modules in every guard test over the code `agtk` ships

The binary is built from `agtk`'s module and the library's. A guard that walks `source/toolkit` alone
passes while the library breaks what it protects.

## Applies to

Tests in `source/toolkit/internal/cli/tests` whose invariant covers the whole binary or module, not
one named package.

## Example

Good: `walkShippedGo(repo, fn)`, or ranging over `moduleDir` and `libraryDir` when `cmd/` counts.

Bad: `filepath.Walk(filepath.Join(repo, "source/toolkit/internal"), fn)`.
