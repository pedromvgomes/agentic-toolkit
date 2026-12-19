---
about: "toleo's managed action.yml downloads the latest toleo release in every job, so this repository cannot pin the toleo binary by editing .toleo.yaml"
saw:
  - .github/actions/toleo/action.yml
  - .github/workflows/toleo.yml
  - .toleo.yaml
---

`.github/actions/toleo/action.yml` is managed output: `toleo repo check` compares it byte for byte in every job of `.github/workflows/toleo.yml`, and `.toleo.yaml` has no setting for the toleo version. The binary the tag and announce jobs run with `contents: write` is whatever toleo release is latest, verified against toleo's own signing key. The stack pinned in `.agentic-toolkit/manifest.yaml` (toleo v0.5.0) pins agent definitions, not this binary. A pin has to be added to toleo's renderer. The owner accepted the float while reviewing the release move.
