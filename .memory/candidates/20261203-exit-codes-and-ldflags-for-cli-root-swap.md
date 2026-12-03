---
about: "Exit-code, JSON, completion and version-stamp couplings a CLI root swap must preserve; update --check exit 10 is read by the release skill; --version stamp is an -X on internal/version.Version in two places"
saw:
  - source/toolkit/internal/cli/root.go
  - source/toolkit/internal/cli/update.go
  - source/toolkit/internal/version/version.go
  - Makefile
  - .goreleaser.yaml
  - agentic/skills/release/SKILL.md
  - source/toolkit/internal/cli/jsonout.go
---
- `update --check` exit 10: `UpdateCheckExitCode` (`update.go:20`), mapped from `*updateNewerErr` in Execute (`root.go:329-333`), message printed on stdout. Documented as "scriptable CI gates can branch on it". The only in-repo caller found (grep of definitions, agentic, .github, docs, install.sh) is `agentic/skills/release/SKILL.md:113` (verify step; run by a person/agent, exit not branched on). No workflow uses it. Still, 10 is public help text (`update.go:49-50`).
- Exit map in Execute: sentinels -> 1 (`root.go:265-304`), guard footers denied -> `GuardFootersExitCode` 2 (`root.go:307-309`), `exitCodeError` carries a code of its own (pr wait 2-7 per ADR 0029, `prwait.go:172-181`), everything else 1 (`root.go:335`). Re-verified [[agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills]]: still true; pointers `root.go:334-335` are now `:335`, guard map `:304-309` is now `:307-309`.
- JSON: every `--json` carries `version: 1` (`jsonout.go:18-20`), marshalled with MarshalIndent; `workflow_show.schema.json` is under cli/. A new root must keep them byte-stable.
- Version: `Version = "dev"` var in `internal/version/version.go`, set by `-X github.com/pedromvgomes/agentic-toolkit/internal/version.Version=` in Makefile:5 and .goreleaser.yaml:26 (goreleaser passes `{{ .Version }}`, no leading v; Makefile passes git describe). `Current()` falls back to ReadBuildInfo, then "dev"; "dev" disables update and the check. Moving the var to another package silently yields "dev" in release binaries (the -X to a missing symbol is not an error) and makes `agtk update` refuse. Cobra `--version` is fed from `version.Current()` (`root.go:122`).
- Completion: `agtk completion <shell>` is cobra's auto command; `completioninstall` execs the on-disk binary (`install.go:242`), so the replacement root must still serve `completion bash|zsh|fish` and run after self-replace (`update.go:113` Install then `:124` completion refresh). Both notes re-verified still-true for update.go pointers.
- Self-replace: `updater/replace.go` EvalSymlinks(os.Executable) then os.Rename of temp (`replace.go:14-60`); archive name mirrors goreleaser (`updater.go` vs `.goreleaser.yaml:30`). `internal/selfupdate/` currently holds only `minisign.pub` (no Go), the signing key for checksums.txt.minisig (release skill step 6).
