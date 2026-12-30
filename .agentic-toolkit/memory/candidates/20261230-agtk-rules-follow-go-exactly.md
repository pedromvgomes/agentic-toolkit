---
about: "agtk-rules must make the same GitHub requests in the same order as agtk, with the same error text"
saw: ["building the agtk-rules port against the shared cases"]
---

The shared cases serve GitHub's answers in order: an extra, reordered or unused request fails a case
(`contracts/agtk-rules/README.md`, `source/toolkit/internal/rulescontract/cases_test.go`). A change to
the reads in `source/toolkit/internal/githubapp` therefore needs the same change in
`source/rules/packages/agtk-rules/src/github/reader.ts`, with no parallel reads.

`source/rules/packages/agtk-rules/src/github/gojson.ts` reproduces the error text of Go's
`encoding/json`, so a Go upgrade that rewords those errors fails the shared cases until the port follows.
