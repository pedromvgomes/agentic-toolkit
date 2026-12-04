# Exit code 2 means a usage error, except for a hook

`agtk` moves onto the vipengele `cli` library, which reserves exit code 2 for a usage error: a
flag that does not parse, a wrong number of arguments. A command can return 2 of its own only when
it carries the library's `ExitsTwo` annotation, and the annotation applies to that command alone.
This amends the exit table of ADR 0029 and the exit codes of `agtk guard footers`.

**`pr wait` reports action needed with exit 8.** The verdicts 0, 3, 4, 5, 6 and 7 keep their
codes; 1 stays the code of a command that never started waiting, such as a malformed pull request
reference. Exit 2 from `agtk` therefore means the same thing on every command: change the
arguments and run it again. A skill that reads `pr wait`'s code branches on 8 where it branched on
2, and a skill rendered before the change reads 2 as "act" on a usage error until it is rendered
again.

**`guard footers` is the one command that opts in.** Claude Code's hook protocol defines exit 2 as
"block this tool call", so a denial has to exit 2, and a guard that fails for any other reason must
block as well. The command carries `ExitsTwo` and `SkipConfig` and wraps everything it returns in
code 2. A usage error on that command blocks too, which is the intended result.

## Considered options

- **Keep 2 for action needed.** `pr wait`'s 2 and the library's usage error 2 are then the same
  number: a mistyped `--poll` reads as "fix the checks". Rejected because the verdict is `agtk`'s
  own choice and moving it costs one code.
- **Lift the reservation for the whole tool.** Simplest in the library, and every command would
  lose "2 means usage". Rejected: only hook commands need it.
- **An explicit wrapper type a command returns for exit 2.** A command that returns a plain
  coded 2 is ignored without a sign, and for a guard that means a denial that does not block.
  Rejected for that failure mode.
- **Regroup every `pr wait` code to leave 2 free.** Moves five codes for no benefit over moving
  one, and breaks every rendered skill in several places.

## Consequences

- Within `guard footers` a denial and a usage error are the same number. Nothing needs to tell
  them apart, since both block.
- `update --check` keeps exit 10, which no `pr wait` verdict uses.
