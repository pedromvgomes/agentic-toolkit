---
about: "moving go.mod to the repo root works for tests and toleo, but a public package can import the toolkit's internal/ only from under source/toolkit/, and proxy.golang.org answers 404 for this repo's root module path"
saw:
  - source/toolkit/go.mod
  - .toleo.yaml
---

Trial in a scratch copy, go1.27.5, imports rewritten to `.../source/toolkit/internal/`: `go test ./...`
exit 0, `go vet` ok. A package at `/factory` fails with "use of internal package not allowed";
at `/source/toolkit/factory` a consumer builds it from a local git mirror.
`go ./...` at the root picks up Go files in `source/*/node_modules` unless go.mod has `ignore`.
toleo 9c0924adcb72, module `.` with `assets`: check, status, graph, repo sync work (chain id `root`);
an `exclude:` entry for a directory without go.mod stops its commits counting (`internal/plan/plan.go:126`).
Seen 2026-12-31, cause unknown: proxy.golang.org `@v/<v>.info` and sum.golang.org `lookup` give 404
for `github.com/pedromvgomes/agentic-toolkit`, though `@v/list` lists tags and direct fetch works.
