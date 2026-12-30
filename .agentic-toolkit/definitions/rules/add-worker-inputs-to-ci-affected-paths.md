---
description: Add every path outside source/worker/ that the Worker reads to the worker=true cases of .github/actions/changes/affected.sh.
---

# Add every path the Worker reads outside its directory to `affected.sh`

CI skips the Worker job on a pull request whose changed paths cannot affect it. A missing path lets
a change that breaks the Worker pass without its check running.

## Applies to

`source/worker` imports, test fixtures, config and scripts that reach outside `source/worker/`.
`.github/actions/changes/affected.sh` lists those paths, and `ci_affected_test.go` in
`source/toolkit/internal/cli/tests` takes a case for each.

## Example

Good: the Worker reads `shared/schema.json`, so `shared/*` joins the `go=true worker=true` case.

Bad: adding the import alone, which leaves a `shared/`-only pull request with `worker=false`.
