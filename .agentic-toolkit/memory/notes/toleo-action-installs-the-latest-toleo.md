---
name: toleo-action-installs-the-latest-toleo
kind: gotcha
description: "The release pipeline runs whatever toleo release is latest, in jobs holding contents: write, and cannot be pinned here because action.yml is managed output that toleo repo check compares."
anchors:
  - path: .github/actions/toleo/action.yml
    blob: 4fbe63d27ce0
  - path: .github/workflows/toleo.yml
    blob: 732dc04c39e9
  - path: .toleo.yaml
    blob: 49086f3fc8d2
confidence: verified
---

`.github/actions/toleo/action.yml:82` runs `gh release download` with no tag, which takes the latest
toleo release. The binary is checked against toleo's own signing key (`:98-107`) and checksum, but
its version floats, including in the tag and announce jobs that hold `contents: write`
(`.github/workflows/toleo.yml:156-163`, `:239-246`).

Editing the action to add a pin does not work: it is managed by toleo (`action.yml:1`), and each job
that installs toleo then runs `toleo repo check` (`toleo.yml:28-29`). `.toleo.yaml` carries no
version setting today. A pin has to come from toleo's renderer. A pipeline that breaks with no
change in this repository may be a new toleo release.
