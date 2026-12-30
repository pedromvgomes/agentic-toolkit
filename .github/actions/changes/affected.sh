#!/usr/bin/env bash
# Prints which CI jobs a change can affect, as `go=` and `worker=` lines.
#
# Usage: affected.sh <event name>, with the changed paths NUL-separated on stdin.
#
# Only a pull request with changed paths can turn a job off.
#
# The Worker reads nothing outside source/worker/ except contracts/. A change that makes it read
# another path adds that path here. `go` is an exclusion because Go tests read files all over the
# repository.
set -euo pipefail

event="$1"
paths=0
go=false
worker=false

while IFS= read -r -d '' path; do
  paths=$((paths + 1))
  case "$path" in
    source/worker/*) worker=true ;;
    Makefile | contracts/* | .github/*) go=true worker=true ;;
    *) go=true ;;
  esac
done

if [[ "$event" != pull_request || "$paths" -eq 0 ]]; then
  go=true
  worker=true
fi

echo "go=$go"
echo "worker=$worker"
