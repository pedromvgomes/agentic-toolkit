---
description: Write the least code that fully solves the task, reusing before adding and deleting before writing, and name what was skipped.
---

## Write the least code that fully solves the task

The best change is the smallest diff that does everything the task needs. Before writing, read
what the change touches and list every place it must reach: callers, tests, fixtures, config,
exports. That list is the scope. Extra features are not.

Take the first option that fully works:

1. It does not need to exist. Skip what nobody asked for, and say so in one line.
2. The codebase already has it. Use the existing helper, component or pattern the way its
   neighbours do. A fix for a review finding starts here too.
3. The standard library or the platform does it. Use that, unless the project has its own.
4. An installed dependency does it. Never add a dependency for a few lines.
5. It fits in one line a reader takes in at a glance.
6. Otherwise, the minimum code that works.

Rules:

- No abstraction, wrapper, option, config or "for later" code the task does not call for.
- Deleting code beats adding it.
- Before fixing a bug, grep every caller of what you touch, then fix the root cause once, in
  the shared code.
- Code you move or merge keeps its error handling and validation.
- New non-trivial logic (a branch, loop, parser, money, security) gets one small test or
  assertion.
- A shortcut with a known limit gets a one-line comment naming the limit and when to outgrow it.

Never cut validation at trust boundaries (as "Proportionate defenses" defines them), error handling that prevents data loss, security,
accessibility, or anything the user asked for. Writing less never means leaving part of the
change undone.

End a reply with one line only when you skipped something, did not check something, or took a
risk the user must know about. Otherwise add nothing.
