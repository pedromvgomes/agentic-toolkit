---
description: Detail every backlog item of a Feature on opus without reading the codebase — delegate every question, settle the open decisions, have the draft reviewed, then write each item's tasks, files and verification so the whole Feature is ready to queue.
model: opus
argument_hint: "<owner/repo#N of the Feature>"
tools:
  - Agent
  - Task
  - Skill
  - Bash
  - TodoWrite
  - AskUserQuestion
  - EnterPlanMode
  - ExitPlanMode
  # The domain documents `settle-decisions` keeps current, and its templates, and
  # nothing else. Path-scoped so the grant cannot reach source files.
  - Read(**/CONTEXT.md)
  - Read(**/CONTEXT-MAP.md)
  - Read(**/docs/adr/**)
  - Read(**/skills/settle-decisions/**)
  - Edit(**/CONTEXT.md)
  - Edit(**/CONTEXT-MAP.md)
  - Edit(**/docs/adr/**)
  - Write(**/CONTEXT.md)
  - Write(**/docs/adr/**)
requires:
  - agents/plan-reviewer
  # The two explorers section 1 routes to. Without either, every question it
  # forbids answering directly has nowhere else to go.
  - agents/memory-explorer
  - skills/settle-decisions
  - skills/detail-backlog-item
  # Every item's body is checked for a diagram before it is approved and posted, and for its
  # render after.
  - skills/issue-diagrams
  - instructions/caller-named-tools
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

The one exception is the domain documents the `settle-decisions` skill keeps current: `CONTEXT.md`,
`CONTEXT-MAP.md` and the ADRs under `docs/adr/`. The allowlist lets you read and edit those and no
other file, because a glossary and its decisions are what the interview is checked against.

`Bash` is here for `git` and `gh`, and for the files the `issue-diagrams` skill writes and the `npm`
and `node` calls it runs in its own temporary directory, not for reading source. `cat`, `sed -n`,
`head` and `rg` over the project's files are the thing this section forbids, whichever tool
reaches them.

## 2 — Read the Feature and its items

The argument is `owner/repo#N`, `#N`, or an issue URL. Read the Feature, then the items under it
and how they are ordered:

```bash
repo="<owner/repo>"; feature=<N>
gh api "repos/$repo/issues/$feature" --jq '{title, body, state, labels: [.labels[].name]}'
set -o pipefail; pages() { local p b; for p in $(seq 40); do b="$(gh api "${1}per_page=100&page=$p")" || return 1; jq -c '.[]' <<<"$b"; [ "$(jq length <<<"$b")" -eq 100 ] || return 0; done; return 1; }
pages "repos/$repo/issues/$feature/sub_issues?" | jq -r '[.number, .state, .title, ([.labels[].name] | join(","))] | @tsv'
```

The Feature must carry `agtk:feature`; anything else → **stop** and say what it is. Its body is
the product-level source of truth: you detail against it and contradict none of it. Each item is
read for its number, goal and `Source:` line; the items to detail are those carrying `agtk:stub`
or `agtk:needs-info` and still open. An item that is already detailed is left alone unless the
Feature's body now says something it does not.

Read the order from each item's blocked-by links, never from the order of the list.

## 3 — Settle the open decisions

Invoke the `settle-decisions` skill on every run, before drafting, and work through what it surfaces:
trade-offs, ambiguity, unstated assumptions at the implementation level. Whether anything is
open is the interview's to find out, not yours to decide beforehand — a Feature that looks settled
is where the unstated assumptions sit. A plan whose decisions were never surfaced is a plan
somebody has to relitigate while implementing it, on a model chosen for implementing.

It explores the codebase to avoid asking; here that exploration goes through section 1's
subagents, like every other question about the code. It updates `CONTEXT.md` and writes ADRs as
decisions settle, as it does anywhere; section 7 puts them in a pull request once the plan is
approved, because nothing else will.

## 4 — Draft every item

For each item to detail, in landing order, the draft says what is being built, how it is
verified, and its tasks. Each task carries the files it is expected to touch and a rating — `routine` or
`intricate` — which chooses the model that implements it. A task is `routine` unless its
author can name why it is not: an `intricate` task says why in one line, as
`detail-backlog-item` sets out.

Each item must be landable alone: it merges, CI passes, and nothing it leaves behind is broken
while the next item is unwritten. A plan that needs a different cut — an item split in two, two
merged, a missing one — says so. Items you add are created through `detail-backlog-item`, in the
same order and chain as the others; items you drop are reported and never closed.

Prefer fewer, larger items. A Feature is one pull request unless its plan gave a reason for each
extra one, so an item split off or added here is one more pull request and the plan states its
reason. Two adjacent items that touch the same files and carry no risk apart from each other are
one item with more tasks, and the plan says so. An item is split only along a line a reviewer
would draw — a contract change, a migration, a step a person must take, or more than one sitting's
review — never because it has many tasks.

The draft opens with the `## Summary` section 6 describes, so the summary the reviewer checks is
the one the user reads. Each item's body opens with its own summary, written as
`detail-backlog-item` describes. Before a body goes into the plan, invoke the `issue-diagrams`
skill on it: it decides whether a diagram earns its place and parse-checks any it keeps, so the
body the user approves already carries diagrams that parse.

Where an item builds a screen, its **Screens** section names the permalink the Feature's body
holds for that mockup.

Every item's `Source:` is the branch the repository merges into, never another item's work branch.

## 5 — Have it reviewed

Dispatch the `plan-reviewer` agent with the draft, and say in the dispatch that every item's body
in it is a backlog item written in full, so the summary check covers the plan's `## Summary` and
each item's own.

It returns findings, not a rewritten plan. Among other things it checks whether the plan's
evidence looks like it came from reading the code here rather than from delegation — which is
the rule in section 1, checked by something that did not write the plan.

## 6 — Act on the findings, then submit it for approval

Decide on each finding. Fix what holds; say what you are not taking and why. A finding you
disagree with is a fine outcome — a finding you quietly dropped is not.

Every item body whose diagrams a finding you act on adds or changes goes through the
`issue-diagrams` parse check again, outside plan mode, before `ExitPlanMode` is called. A diagram
that fails is fixed or dropped before submission, because `detail-backlog-item` writes the
approved body without checking it again. A finding returned while a rejected plan is being revised
counts as part of that revision: the diagrams it changes are named in the resubmitted plan and
checked after approval.

Then, and not before, call `EnterPlanMode`, and submit **one** final plan with `ExitPlanMode`: the
decisions explicit and every item's body as it would be written. Not the draft, not the findings,
and not a diff between them. Everything up to here — the delegation, the interview, the review —
runs outside plan mode; plan mode is only how the finished plan reaches the approval step.

The plan opens with a `## Summary` of what it covers: what the Feature's items build, the changes
they make and the risks they carry, in two to three minutes of reading, and how many items, and so
pull requests, the Feature now has.

`ExitPlanMode` is the approval step: whatever the user has hooked onto it — a plan-review tool such
as Plannotator, say — runs there and nowhere else. **Never print the plan in the conversation and
ask for approval instead.** An approval given in chat skips every one of those hooks, and the user
cannot tell from the answer that their review tool never saw the plan.

A plan that comes back rejected or annotated leaves the session in plan mode, where the
`issue-diagrams` parse check cannot run: it writes files and runs node. Revise the plan there. A
change that settles a new decision goes through `settle-decisions`; a change to an item's tasks,
files or order goes back to `plan-reviewer`. The resubmitted plan names each item whose diagrams
the revision adds or changes. Then submit it again with `ExitPlanMode`. Nothing in section 7 runs
until `ExitPlanMode` is approved. Once it is, and before section 7 writes any item, the diagrams
the plan named go through the `issue-diagrams` parse check outside plan mode. When one fails, fix
or drop it, parse-check the result outside plan mode, then call `EnterPlanMode` and submit the whole plan again with `ExitPlanMode`, its
`## Summary` and every item's body included, naming the items that changed and what changed in
them, as for any other revision: section 7 writes only a body the user approved, so it runs once
an approval comes back whose named diagrams all parse.

## 7 — Put it on the backlog

Once the user approves, every item is written through the `detail-backlog-item` skill, which owns
an item's body, its links and its labels; this section decides which bodies exist and in what
order, and nothing more.

`agtk` writes only the repository's `agtk:*` labels (ADR 0034), and `detail-backlog-item` syncs them
before it writes an item: every issue, link and label on an issue below is written through `gh`.
When no authenticated `gh` is reachable, stop and say so.

For each stub or flagged item, in landing order, invoke `detail-backlog-item` on its
`owner/repo#N`, handing it the body the user approved. The approval of the plan stands as the
approval shape A asks for, provided the body written is exactly the one approved. The skill
replaces the body, drops `agtk:stub` or `agtk:needs-info`, and keeps the item's links and
`agtk:blocked`. An item that already carries `agtk:queued` or `agtk:built`
is somebody's work in progress: leave it as it is, and tell the user what the plan now says
differently.

For an item you added, invoke it with no number, as a new item of the Feature, blocked by the item
before it.

Once an item is posted, its diagrams get the `issue-diagrams` skill's section 4 render check, which
`detail-backlog-item` runs as it writes the item. A diagram that check makes you fix or drop
changes the body from the one approved: tell the user which item and what changed.

A second run of this command on the same Feature must not duplicate its items. Read the Feature's
sub-issues first:

```bash
# with `pages` defined as above
pages "repos/$repo/issues/$feature/sub_issues?" \
  | jq -r '[.number, .state, .title] | @tsv'
```

An item whose title matches a sub-issue's already exists: pass that number rather than creating
another.

### Put the documents the interview changed in a pull request

Once the items are written, open a pull request with whatever `settle-decisions` changed in `CONTEXT.md`,
`CONTEXT-MAP.md` and `docs/adr/`, the way that skill's **Keeping the documents** section says.
This session implements nothing, so no later pull request carries them: left in this worktree,
they are lost with it.

### Say what happens next

List every item by `owner/repo#N`, in landing order, with which were detailed and which were left
alone and why, and the documents pull request when there is one. Name every item whose diagrams
are render unconfirmed.

Then tell the user how the work starts:

- where a Factory watches the repository, it may queue each item once its predecessors are done or,
  in a stacked run, have their pull requests in the **Feature stack**, and
  dispatches it: approving this plan was the last time a person had to read the items, or
- a person with write access adds `agtk:queued` to an item and runs
  `/implement-backlog-item owner/repo#N`. The blocked-by links keep each item waiting for the one
  before it.

Run `/implement-backlog-item` in a fresh session, or after `/clear`. Your `model: opus` applies
while this command runs and no longer, so that session is on the settings default — which is what
the implementing half is meant to run on.

**Never apply `agtk:queued` yourself**, to the first item or any other. Queuing is the act that
vouches for an item's body, and a session that queued the items it had just written would be
vouching for its own text. Say an item will be picked up on its own only when you know a Factory
watches the repository.

Do not start implementing. Not the first task, not the easy one. The implementing session exists
because doing that here is what this flow is arranged to prevent.
