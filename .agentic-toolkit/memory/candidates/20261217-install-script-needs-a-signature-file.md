---
about: "The generated install.sh stops on a missing checksums.txt.minisig before AGTK_ALLOW_UNSIGNED is read, so that variable only covers a missing minisign binary"
saw:
  - install.sh
  - source/toolkit/internal/cli/tests/install_script_test.go
---

`install.sh` is `installscript.Render` of `selfupdate.Config` and a test compares it byte for byte, so its behaviour changes only in the library. It downloads `checksums.txt.minisig` unconditionally and fails on a 404 before `AGTK_ALLOW_UNSIGNED` is consulted. A release published without a signature (every release before v0.22.1) therefore cannot be installed by the script at all; `AGTK_ALLOW_UNSIGNED=1` installs on the checksum alone only when `minisign` is not installed.
