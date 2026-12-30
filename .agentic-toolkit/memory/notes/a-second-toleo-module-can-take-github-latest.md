---
name: a-second-toleo-module-can-take-github-latest
kind: gotcha
description: A release of a second toleo module can become this repo's GitHub Latest release, which install.sh and agtk update read as the newest agtk.
anchors:
  - path: .toleo.yaml
    blob: 49086f3fc8d2
  - path: install.sh
    blob: d0d6a7f1d9b9
  - path: source/toolkit/internal/selfupdate/selfupdate.go
    blob: c29c52d18d48
confidence: suspect
---

`install.sh:173-178` takes the newest release from the `/releases/latest` redirect.

Reported from reading external sources, not re-checked by the curator:

- toleo (pseudo-version 9c0924adcb72) sets `Latest` per module, for a stable release with no higher tag
  of that module (`internal/publish/publish.go`), sent as `make_latest`; no `.toleo.yaml` key turns it
  off.
- `go.vipengele.org/update@v0.2.4` follows `/releases/latest` on the Stable channel, and a tag that is
  not `vX.Y.Z` is an error with no fallback to the release list. Binaries already installed could not be
  fixed by a change here.
- Unknown: whether GitHub leaves the slashes of a tag unescaped in the redirect `install.sh` reads.
