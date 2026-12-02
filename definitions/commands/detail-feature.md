---
description: Detail every backlog item of a Feature on opus without reading the codebase — delegate every question, challenge the open decisions, have the draft reviewed, then write each item's tasks, files and verification so the whole Feature is ready to queue.
model: opus
argument_hint: "<owner/repo#N of the Feature>"
tools: [Agent, Task, Skill, Bash, TodoWrite, AskUserQuestion, ExitPlanMode]
requires:
  - agents/plan-reviewer
  # The two explorers section 1 routes to. Without either, every question it
  # forbids answering directly has nowhere else to go.
  - agents/memory-explorer
  - skills/challenge
  - skills/detail-backlog-item
---

Detail the backlog items of the Feature: $ARGUMENTS

You are on opus. That is the expensive part of this flow and the only part that should be, so
spend it on judgment and spend nothing on reading.

A **Feature** is detailed for people: its behaviour, its acceptance criteria and its mockups are
already written, and its **Backlog item**s exist as stubs holding a goal and nothing to implement.
Your job is the implementation level: for each item, the plan, the tasks, the files each task may
touch, a rating for each, and how it is verified — all of them, so that the whole Feature can be
queued and implemented one item after another without anybody detailing as it goes. The terms are
in `CONTEXT.md`.

## 0 — Refuse to plan in the wrong place

Check the branch:

```bash
git rev-parse --abbrev-ref HEAD
```

If it is the repository's default branch, **stop**. Say that this needs a feature branch in its
own worktree. Do not create one — where somebody's work happens is theirs to choose.

## 1 — Never read the codebase yourself

You do not open source files, and you do not grep. Every question about the code goes to a
subagent, and which one depends on the kind of question:

| Question | Goes to |
|---|---|
| Why is this built this way? What breaks if I change X? What constrains this? Has this been tried? | `memory-explorer` |
| Where is X? What calls Z? What is in module P? | `Explore`, with `model: haiku` |

Pass `model: haiku` on **every** `Explore` call. Its default is not haiku, and a survey run on
anything dearer is the cost this arrangement exists to avoid.

**A survey that needs synthesis is an understanding question.** "List the adapters" is a
listing; "how do the adapters differ, and which would this change break" is not, whatever it
looks like. Route the second to `memory-explorer` — it consults the memory store first, and the
answer is one somebody has often paid for already.

Do not create another explorer. These two cover it, and a third would need a rule for when it
wins.

`Bash` is here for `git` and `gh`, not for reading source. `cat`, `sed -n`, `head` and `rg` over
the project's files are the thing this section forbids, whichever tool reaches them.

## 2 — Read the Feature and its items

The argument is `owner/repo#N`, `#N`, or an issue URL. Read the Feature, then the items under it
and how they are ordered:

```bash
repo="<owner/repo>"; feature=<N>
gh issue view "$feature" --repo "$repo" --json title,body,labels,state
gh api --paginate "repos/$repo/issues/$feature/sub_issues" --jq '.[] | [.number, .state, .title, ([.labels[].name] | join(","))] | @tsv'
```

The Feature must carry `agtk:feature`; anything else → **stop** and say what it is. Its body is
the product-level source of truth: you detail against it and contradict none of it. Each item is
read for its number, goal and `Source:` line; the items to detail are those carrying `agtk:stub`
or `agtk:needs-info` and still open. An item that is already detailed is left alone unless the
Feature's body now says something it does not.

Read the order from each item's blocked-by links, never from the order of the list.

## 3 — Challenge the open decisions

If the Feature carries decisions that are not settled at the implementation level — trade-offs,
ambiguity, unstated assumptions — invoke the `challenge` skill and work through them before
drafting. A plan whose decisions were never surfaced is a plan somebody has to relitigate while
implementing it, on a model chosen for implementing.

## 4 — Draft every item

For each item to detail, in landing order, the draft says what is being built, how it is
verified, and its tasks. Each task carries the files it may touch and a rating — `routine` or
`intricate` — which chooses the model that implements it. Rate by how much judgment the task
needs, not by how many lines it touches.

Each item must be landable alone: it merges, CI passes, and nothing it leaves behind is broken
while the next item is unwritten. A plan that needs a different cut — an item split in two, two
merged, a missing one — says so. Items you add are created through `detail-backlog-item`, in the
same order and chain as the others; items you drop are reported and never closed.

Prefer fewer, larger items. Two adjacent items that touch the same files and carry no risk apart
from each other are one item with more tasks, and the plan says so. An item is split only along a
line a reviewer would draw — a contract change, a migration, a step a person must take, or more
than one sitting's review — never because it has many tasks.

Where an item builds a screen, its **Screens** section names the permalink the Feature's body
holds for that mockup.

Every item's `Source:` is the branch the repository merges into, never another item's work branch.

## 5 — Have it reviewed

Dispatch the `plan-reviewer` agent with the draft.

It returns findings, not a rewritten plan. Among other things it checks whether the plan's
evidence looks like it came from reading the code here rather than from delegation — which is
the rule in section 1, checked by something that did not write the plan.

## 6 — Act on the findings, then present once

Decide on each finding. Fix what holds; say what you are not taking and why. A finding you
disagree with is a fine outcome — a finding you quietly dropped is not.

Present **one** final plan to the user for approval, with the decisions explicit: every item's
body as it would be written. Not the draft, not the findings, and not a diff between them.

## 7 — Put it on the backlog

Once the user approves, every item is written through the `detail-backlog-item` skill, which owns
an item's body, its links and its labels; this section decides which bodies exist and in what
order, and nothing more.

`agtk` writes nothing to GitHub: every issue, label and link below is created through `gh`. When no
authenticated `gh` is reachable, stop and say so.

For each stub or flagged item, in landing order, invoke `detail-backlog-item` on its
`owner/repo#N`, handing it the body the user approved. The approval of the plan stands as the
approval shape A asks for, provided the body written is exactly the one approved. The skill
replaces the body, drops `agtk:stub` or `agtk:needs-info`, and keeps the item's links and
`agtk:blocked`. An item that already carries `agtk:queued` is somebody's work in progress: leave
it as it is, and tell the user what the plan now says differently.

For an item you added, invoke it with no number, as a new item of the Feature, blocked by the item
before it.

A second run of this command on the same Feature must not duplicate its items. Read the Feature's
sub-issues first:

```bash
gh api --paginate "repos/$repo/issues/$feature/sub_issues" \
  --jq '.[] | [.number, .state, .title] | @tsv'
```

An item whose title matches a sub-issue's already exists: pass that number rather than creating
another.

### Say what happens next

List every item by `owner/repo#N`, in landing order, with which were detailed and which were left
alone and why.

Then tell the user how the work starts — and that only a person starts it. Each item starts once a
person with write access has read its body and added `agtk:queued`; queuing is what vouches for
the body. They can queue them all, since the blocked-by links keep each item waiting for the one
before it. After that:

- they run `/implement-backlog-item owner/repo#N` in a session themselves, or
- where a Factory watches the repository, it dispatches each item as its predecessor lands.

Run `/implement-backlog-item` in a fresh session, or after `/clear`. Your `model: opus` applies
while this command runs and no longer, so that session is on the settings default — which is what
the implementing half is meant to run on.

**Never apply `agtk:queued` yourself**, to the first item or any other. Queuing is the act that
vouches for an item's body, and a session that queued the items it had just written would be
vouching for its own text. Never say an item will be picked up on its own: nothing runs it until
a person has queued it and then runs it or leaves it to a Factory.

Do not start implementing. Not the first task, not the easy one. The implementing session exists
because doing that here is what this flow is arranged to prevent.
