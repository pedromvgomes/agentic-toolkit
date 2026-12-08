---
name: config-dir-is-shared-with-the-github-app-registration
kind: gotcha
description: The App's config.yaml and the GitHub App registration share one directory (identity DirName agentic-toolkit, XDG layout on every OS); changing either orphans registered Apps.
anchors:
  - path: source/toolkit/internal/githubapp/credential.go
    blob: 8a6deaaed1a3
  - path: source/toolkit/internal/cli/tests/update_config_test.go
    blob: d8084bc8b708
confidence: verified
---

`githubapp.Dir()` (`githubapp/credential.go:62-70`) resolves `paths.Config` for `identity.Agtk()` (DirName
`agentic-toolkit`) with `paths.LayoutXDG` on every operating system, and the vipengele App uses the same layout, so both
give `$XDG_CONFIG_HOME/agentic-toolkit` or `~/.config/agentic-toolkit`.
`TestTheRegistrationDirectoryIsAgtksConfigDirectory` (`update_config_test.go:217`) pins that they agree. Changing
`DirName` or the layout orphans registered Apps.
