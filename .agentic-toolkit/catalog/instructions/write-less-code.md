---
description: Write the least code that fully solves the task, reusing before adding and deleting before writing, rethink an approach whose fixes need fixing, and name what was skipped.
---

## Write the least code that fully solves the task

The best change is the smallest diff that does everything the task needs. Before writing, list every
place the change must reach (callers, tests, fixtures, config, exports); that list is the scope, and
extra features are not. Prefer, in order: not building it (say so in one line), the codebase's own
helper or pattern, the standard library, an installed dependency (never add one for a few lines),
then the minimum new code. No abstraction, option or "for later" code the task does not call for;
deleting beats adding.

- Before fixing a bug, grep every caller of what you touch and fix the root cause once, in the
  shared code.
- Code you move or merge keeps its error handling and validation.
- New non-trivial logic (a branch, loop, parser, money, security) gets one small test.
- A shortcut with a known limit gets a one-line comment naming the limit.

Never cut validation at trust boundaries (see "Proportionate defenses"), error handling that
prevents data loss, security, accessibility, or anything asked for; less code never means leaving
part of the change undone. End a reply with one line only when you skipped something, did not check
something, or took a risk the user must know about.

### When a fix needs a fix

A fix that causes or leaves another problem in the same place says the approach is weak, not that the
fix was careless. Do not fix it again, and do not rewrite the same approach more neatly. Stop and
rethink it:

1. List every problem the place has had, and name what they share: the assumption, the state that is
   guessed, or the responsibility in the wrong place.
2. Ask whether the thing is needed at all, then for a design where those problems cannot occur. A
   design that handles each of them with a check is the old one.
3. Replace the old approach and delete what it needed. When that changes what was agreed, put it to
   the person first, with what the rethink found.

Moving the problem to an issue, or dismissing it, does not make a weak approach sound.
