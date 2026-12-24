---
name: install-script-needs-a-signature-file
kind: gotcha
description: install.sh fails on a release with no checksums.txt.minisig before AGTK_ALLOW_UNSIGNED is read; that variable covers only a missing minisign binary, so an unsigned release cannot be installed by the script.
anchors:
  - path: install.sh
    blob: d0d6a7f1d9b9
  - path: source/toolkit/internal/cli/tests/install_script_test.go
    blob: 2ac155beebbf
confidence: verified
---

`install.sh:208-215` downloads `checksums.txt.minisig` unconditionally and fails on a 404.
`AGTK_ALLOW_UNSIGNED` is consulted only later, in the branch where `minisign` is not installed
(`:232-235`). So `AGTK_ALLOW_UNSIGNED=1` does not install a release published without a signature,
whatever its name suggests; with `minisign` installed the variable is never read.

The script is generated: `TestInstallScriptIsWhatInstallscriptRenders`
(`source/toolkit/internal/cli/tests/install_script_test.go:36`) holds it to what the update library
renders, so changing this behaviour means changing the library, not editing `install.sh`.
