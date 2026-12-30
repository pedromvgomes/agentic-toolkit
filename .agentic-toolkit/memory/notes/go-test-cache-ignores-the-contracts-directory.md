---
name: go-test-cache-ignores-the-contracts-directory
kind: gotcha
description: go test's result cache is said to ignore files outside the module root, so a contracts/-only change may replay a cached pass of the ingest contract test.
anchors:
  - path: source/toolkit/internal/usageingest/contract_test.go
    blob: 1d7ea298bdc2
  - path: .github/workflows/ci-test.yml
    blob: 813a92419904
confidence: suspect
---

`source/toolkit/internal/usageingest/contract_test.go:23` reads `contracts/usage-ingest/v1`, outside the
module root `source/toolkit`. Go's `cmd/go/internal/test/test.go` (read in go1.27.5, around lines
2049-2063, not re-read by the curator) skips stat and open entries outside the package's module root
when it computes the cache key. `.github/workflows/ci-test.yml:23` enables the `setup-go` cache.

Inferred, not observed: whether the restored CI cache actually holds a result for this package. Run it
with `-count=1` after a contracts-only change.
