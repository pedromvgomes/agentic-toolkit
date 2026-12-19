---
about: "The lean stack's render tests stage the stack from an explicit file list, so every definition added to lean.yaml must be added to that list"
saw:
  - source/toolkit/internal/cli/tests/lean_stack_render_test.go
---

`leanAndSharedWorkdir` in `source/toolkit/internal/cli/tests/lean_stack_render_test.go` copies
`stacks/lean.yaml` and each file it lists by name into a fixture repository. A definition added
to `lean.yaml` but not to that list makes every test using the fixture fail at render with an
`lstat` error for the missing file, review notes included.
