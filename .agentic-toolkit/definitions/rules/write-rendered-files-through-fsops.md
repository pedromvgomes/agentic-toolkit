---
description: Write a whole-owned rendered file only through fsops, never in place, and decide whether it is current with NeedsWrite, never from the mode on disk.
---

# Write and compare whole-owned rendered files only through `fsops`

Writing in place follows a committed link and puts the content, executable bit included, wherever
it points. The mode on disk depends on the umask and the mount, so comparing it rewrites or reports
files that no render would change.

## Applies to

Adapter code under `source/toolkit/internal/adapters` that writes or drift-checks a file tracked in
`.agtk-manifest.json`. A new write path also runs `CheckContainment` over its ops before writing
anything, except under `--scope user`.

## Example

Good: `wholeOps.ApplyWholeOp(op, manifest, newManifest, opts.Stdout)`, and `op.NeedsWrite(manifest)`
in `Diff`.

Bad: `os.WriteFile(op.AbsPath, op.Content, 0o755)`, or `info.Mode().Perm() != 0o755` to report drift.
