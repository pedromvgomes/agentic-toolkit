---
about: "Editing a built-in reviewer prompt changes the code-review dry-run goldens, which are rewritten with go test -update-golden"
saw:
  - source/toolkit/internal/cli/tests/helpers_test.go
  - source/toolkit/internal/cli/tests/testdata/golden/code-review/run-dry-run.txt
---

`agtk code-review run --dry-run` prints the assembled prompt, and the goldens under
`source/toolkit/internal/cli/tests/testdata/golden/code-review/` record it, so any edit to
`source/toolkit/internal/reviewrun/prompts/*.md` fails `TestEveryCodeReviewCommandPrintsWhatItsGoldenRecords`.
The `-update-golden` flag declared in `helpers_test.go` rewrites them:
`go -C source/toolkit test ./internal/cli/tests -run TestEveryCodeReviewCommandPrintsWhatItsGoldenRecords -update-golden`.
Read the resulting diff: it should hold only the prompt text that changed.
