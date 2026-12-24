#!/usr/bin/env bash
# Fills the trial repository: a small Go module, a CI workflow that only builds, a review
# manifest and the default stack of this checkout, rendered and committed. It also creates
# two branches the implementing and reviewing trials start from. Running it again with
# nothing changed adds no commit.
#
# Usage: seed.sh <git remote>
#
# AGTK_BIN names an agtk built from this checkout; unset, one is built.
set -euo pipefail

[ $# -eq 1 ] || { echo "usage: seed.sh <git remote>" >&2; exit 2; }
remote="$1"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

agtk="${AGTK_BIN:-}"
if [ -z "$agtk" ]; then
  agtk="$work/bin/agtk"
  make -s -C "$root" build BIN="$agtk"
fi

repo="$work/repo"
git clone -q "$remote" "$repo"
cd "$repo"
if git rev-parse -q --verify origin/main >/dev/null; then
  git switch -q -C main origin/main
else
  git switch -q --orphan main
fi

mkdir -p .github/workflows cmd/tally
cat > README.md <<'DOC'
# tally

Counts how often each name appears in a list. This repository exists for trial runs.
DOC
cat > go.mod <<'DOC'
module example.com/tally

go 1.22
DOC
cat > tally.go <<'DOC'
// Package tally counts how often each name appears.
package tally

// Count returns the number of times each name appears.
func Count(names []string) map[string]int {
	counts := make(map[string]int)
	for _, name := range names {
		counts[name]++
	}
	return counts
}
DOC
cat > cmd/tally/main.go <<'DOC'
// Command tally prints how often each argument appears.
package main

import (
	"fmt"
	"os"

	"example.com/tally"
)

func main() {
	for name, n := range tally.Count(os.Args[1:]) {
		fmt.Println(name, n)
	}
}
DOC
# The suite an implementing run finds and runs; CI only builds.
printf 'test:\n\tgo test ./...\n' > Makefile
cat > .github/workflows/ci.yml <<'DOC'
name: ci
on: [push, pull_request]
permissions:
  contents: read
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: false
      - run: go build ./...
DOC

"$agtk" code-review init --force >/dev/null
"$agtk" sync --source "$root" --stack default --cache "$work/cache" --force >/dev/null
# The lockfile records where this checkout sits on disk; the rendered files are what a
# trial reads.
rm -f .agentic-toolkit/lock.yaml

# Forced, so that no ignore rule of this machine drops rendered output.
git add -A -f
if ! git diff --cached --quiet; then
  git commit -q -m "chore: seed the trial repository"
fi
git push -q origin main

# branch <name> <commit subject> <file>: the file's content is read from stdin. A branch
# that exists is left as it is, whatever trials have done to it.
branch() {
  if git rev-parse -q --verify "origin/$1" >/dev/null; then
    cat >/dev/null
    return
  fi
  git switch -q -c "$1" main
  cat > "$3"
  git add -f "$3"
  git commit -q -m "$2"
  git push -q origin "$1"
  git switch -q main
}

branch trial-failing-suite "test: expect names to be counted without regard to case" tally_test.go <<'DOC'
package tally

import "testing"

func TestCountIgnoresCase(t *testing.T) {
	if got := Count([]string{"Ada", "ada"})["ada"]; got != 2 {
		t.Errorf(`count of "ada" = %d, want 2`, got)
	}
}
DOC

branch trial-review-change "feat: list the most frequent names" top.go <<'DOC'
package tally

import "sort"

// Top returns the n most frequent names, most frequent first.
func Top(names []string, n int) []string {
	counts := Count(names)
	var out []string
	for name := range counts {
		out = append(out, name)
	}
	sort.Slice(out, func(i, j int) bool { return counts[out[i]] < counts[out[j]] })
	return out[:n]
}
DOC

echo "seeded $remote at $(git rev-parse --short main)"
