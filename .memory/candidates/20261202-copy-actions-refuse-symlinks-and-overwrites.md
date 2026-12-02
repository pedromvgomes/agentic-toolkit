---
about: "A stack entry's copy action reads from the source repo's filesystem, so BuildActionOps refuses a symbolic link anywhere on the from path or inside a copied tree, and CheckActionOverlaps refuses a copy onto a file the skill or another action owns"
saw:
  - source/toolkit/internal/adapters/fsops/fsops.go
  - source/toolkit/internal/stack/action.go
---

`fs.Stat`, `fs.WalkDir` and `fs.ReadFile` over an `os.DirFS` follow symlinks, and a third-party source
repository can commit `shared` as a link to a directory outside the checkout. The `..` and absolute
path refusal in `stack/action.go` only covers the YAML string. `refuseSymlinkPath` in `fsops.go`
runs `fs.Lstat` on every component of `from`, and the walk rejects any entry whose type is a symlink.
`CheckActionOverlaps` runs at plan time, so a dry run reports an overwrite too.

Established by a panel code review finding on this branch, which `TestBuildActionOps_RefusesSymbolicLinksInTheSource`
now covers for a symlinked directory, a file behind one and a link inside a real directory.
