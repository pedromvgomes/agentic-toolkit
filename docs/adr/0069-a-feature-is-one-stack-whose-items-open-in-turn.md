# A Feature is one stack whose items open in turn

Amends `docs/adr/0064-the-factory-queues-and-a-hash-stands-in-for-the-edit-history.md` for when an
item is ready, `docs/adr/0034-a-retired-label-is-deleted-only-by-a-person.md` for the states an item
can be in, and `docs/adr/0066-a-repository-states-its-rules-in-documents-a-review-reads-at-the-base.md`,
`docs/adr/0045-review-notes-replace-convention-docs.md` and
`docs/adr/0050-a-stack-may-carry-review-notes.md` for which branch a stacked review takes its
rules from.

The **Factory** takes a whole **Feature** to open pull requests without a person merging in between,
so an item has to start on work that has not merged. The items of a **Wave** are built in parallel,
while a GitHub stack is a single line.

## Decision

**A Feature's pull requests form one native GitHub stack.** The items of a wave are built side by side
and join it one at a time.

**The Factory dispatches one session per item, and `implement-backlog-item` only cooperates.** The
Factory decides which items run and in what order, and queues each just before starting it.
`agtk backlog verify` does not change (ADR 0028). An item is ready when each **Predecessor** is closed as
completed or has its pull request in the stack.

**An item whose turn has not come is built, then its session ends.** It pushes its branch and leaves
the item in the state `agtk:built`. When the pull request below is through, the Factory queues the item
again, and a second session moves the branch onto it, tests and reviews it, and opens the pull request.

**A stacked review compares with the pull request below and takes its rules from the branch the stack
lands on.** The base of a stacked pull request is another unattended session's unmerged work. Rules read
there would let one item loosen what the next is judged by, and a change never excuses itself.

## Considered options

- **A skill that loops over a Feature's items in one session.** The session's context grows with every
  item. Giving each item its own subagent avoids that, but claude.ai's cloud sessions allow one layer
  of subagents, and an item's session needs a layer for its own **Implementer**s.
- **A session that stays alive until its turn.** It holds one of the **Dispatcher**'s slots for hours,
  and a waiting session and a dead one look the same from GitHub.
- **Stacking an item on its predecessor only**, so that independent items target the default branch.
  An item with two open predecessors then has no single base and waits for a person to merge.
- **One item at a time.** The stack is the same, and nothing is built in parallel.
- **Branches based on each other without a GitHub stack.** A squash merge of the lowest leaves its
  original commits in every branch above, which then has to be repaired by hand.
- **A trust rule that skips `agtk:queued`.** It is needed only where two dispatchers race for an item,
  and there is one dispatcher.

## Consequences

- An item built ahead of its turn takes two sessions, and its tests and review run again after the move.
- The pull request phase of a wave is serial.
- Work is built on work no person has looked at. The person's first look is at the whole stack.
- Only a suspected prompt injection that the owner has not cleared keeps an item from building on an
  open pull request: `agtk:needs-human` has many other causes, so the label decides nothing.
- `Closes` lines work throughout a stack: GitHub applies them when each pull request lands.
- Merging part of a stack makes GitHub rewrite the branches above, so their heads are new and their
  reviews are due again. Landing the whole stack at once avoids it.
- A stacked branch above the lowest never takes its base in by a merge commit, since a stack merges only
  while each branch continues the one below.
- A repository without GitHub stacks cannot run a Feature this way.
