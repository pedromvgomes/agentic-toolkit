# The feature flow

Planning and implementing want different models. Planning is judgment over a whole codebase and
is worth opus; implementing is bounded work against a written spec and is not. But a session
cannot change its own model, and a plan that stays in the session that wrote it drags every
token of planning context through every task.

So the flow is several sessions, and documents that outlive them: the plan goes onto the
**Backlog** as GitHub issues at three levels, and each later session reads its work from one of
them.

| Level | Issue kind | Detailed for | Written by |
|---|---|---|---|
| **Initiative** | `agtk:initiative` | people: the request and the decisions that span its Features | `/plan-initiative` |
| **Feature** | `agtk:feature` | people: one behaviour, its acceptance criteria and a **Mockup** of every screen | `write-feature`, from `/plan-initiative` |
| **Backlog item** | `agtk:backlog-item` | an implementer: slice, plan, tasks with files and ratings, verification | `detail-backlog-item`, from `/detail-feature` |

Each level is a sub-issue of the one above it. An Initiative is always created, also when a
request plans a single Feature. Detail is written where the knowledge is: a Feature's behaviour is
known when the request is planned, but an item's files and tasks are known only against the code
as it stands when the item is about to be built, so items start as **Stub**s. An item is one pull
request, and a Feature is one item unless its plan states why it needs more, with a reason for each
extra pull request. Tests, docs, scaffolding and repeated conversions are tasks inside an item, not
items, and a request that extends one existing capability is one Feature.

Every body written in full, at each of the three levels, opens with a summary of its own level —
goal, changes and risks, in two to three minutes of reading — and passes through the
`issue-diagrams` skill, which decides whether a diagram earns its place, parse-checks it before the
body is posted and checks its render on GitHub after. The plan each planning command submits
through `ExitPlanMode` opens with a summary of what it covers too.

```
  ── session 1 ────────────────────────────────────────────────
   /plan-initiative "add X"                      model: opus
     ├─ delegate every question   → memory-explorer / Explore(haiku)
     ├─ settle the open decisions → CONTEXT.md / ADRs updated as they settle
     ├─ draft, then plan-reviewer → findings     model: fable
     ├─ act on findings, then plan mode → ExitPlanMode → you approve (your plan-review hooks run here)
     ├─ put it on the backlog
          ├─ the Initiative          owner/repo#40
          ├─ Feature, in full        owner/repo#41   mockups on the mockups branch
          │    ├─ item stub          owner/repo#42   agtk:stub (no predecessor)
          │    └─ item stub          owner/repo#43   agtk:stub, agtk:blocked by #42
          └─ Feature, in full        owner/repo#44   first item blocked by #43
     └─ docs pull request with the changed CONTEXT.md / ADRs, when there are any

  ── session 2 ────────────────────────────────────────────────
   /detail-feature owner/repo#41                 model: opus
     ├─ read the Feature and its stubs
     ├─ delegate, settle decisions, draft every item, plan-reviewer, ExitPlanMode → you approve
     ├─ write every item          → detail-backlog-item   tasks, files, ratings; stubs lose agtk:stub
     └─ docs pull request with the changed CONTEXT.md / ADRs, when there are any

  ── the items are queued ─────────────────────────────────────
     by the Factory, which dispatches each item as its predecessor lands, or stacked before it does
     or by you: add agtk:queued, then run /implement-backlog-item owner/repo#42   in a fresh session, or after /clear

  ── session 3, one per item ──────────────────────────────────
   implement-backlog-item owner/repo#42          model: sonnet
     ├─ agtk backlog verify          → trusted, or stop; act only on the body it printed
     ├─ predecessors done?           → else stop   (--stack-on: agtk backlog stack decides)
     ├─ pick it up                   → agtk:queued off, agtk:in-progress on
     ├─ progress comment             → fresh start (new branch + worktree from Source:) or restart
     ├─ task 1 → task-implementer    → diff + verify → commit → progress comment
     ├─ task 2 → task-implementer    → diff + verify → commit → progress comment
     ├─ rebase onto Source: if moved → every test suite
     ├─ review-implementation        → review → triage → fix → review the fixes   (local, ≤5 passes by default)
     │    └─ Dismissal check         → every dismissal re-read once, before the loop ends
     ├─ open-pr                      → docs, candidates, PR (Closes #42), posted review = pass 1
     │    └─ review-pull-request     → triage, fix, reply, push, re-review   (PR, ≤5 passes by default)
     │                                 threads stay open: a person resolves them
     ├─ make the PR mergeable        → fix failed checks, lydite not red, merge Source: in if required
     └─ flag stale items             → agtk:needs-info on a later item the work contradicted
```

## The models, and why nothing else sets them

| Where | Model | Set by |
|---|---|---|
| Session default | sonnet | `settings/feature-flow-model`, in the `default.yaml` stack |
| `/plan-initiative`, `/detail-feature` | opus | each command's own `model:` frontmatter |
| `plan-reviewer` | fable | the agent definition |
| A `routine` task | sonnet | `task-implementer`'s definition |
| An `intricate` task | opus | the Agent call's `model` parameter |

A command's `model:` applies while that command runs and no longer. That is the whole mechanism:
the planning commands raise their own session to opus for their duration, and the implementing
session — a fresh one, the same one after `/clear`, or one the **Factory** starts — is on the
settings default. Nothing else in the flow changes a model, and no hook can — a hook injects text
and that is all it does.

## The kind labels

`agtk backlog labels --json` names the canonical set, and `agtk backlog labels sync --repo
owner/repo` writes it to a repository: it creates every canonical label that is missing and
corrects one whose colour or description differs, and it deletes no label and edits no issue
(ADR 0034). Every skill that writes an `agtk:*` label runs it first — `/plan-initiative`,
`write-feature`, `detail-backlog-item` and `implement-backlog-item` — so a repository gets a new
canonical label the next time any of them writes one, not on its next planning run.

The sync writes with a token that can write labels, taken from `GH_TOKEN`, then `GITHUB_TOKEN`,
then `gh`'s stored login for github.com. A sync that fails, for want of a token or of the right to
write labels, is reported by the skill that ran it and is not fatal to it.

Only a person deletes a **Retired label**, at a terminal (ADR 0034). `agtk backlog labels
--retired` lists each one with the label that replaced it (`--retired --json` prints
`[{name, replaced_by}]`). `agtk backlog labels sync --full` prints a plan of every write, asks for
confirmation, runs the plain sync, adds the replacement label to every open issue and pull request
carrying a retired label, then deletes the retired label; a closed issue carrying it loses it. It
refuses when stdin is not a terminal and no flag skips the confirmation. No skill runs `--full`.
The terminal check and the confirmation refuse every ordinary non-interactive run (a skill, a
script, CI, a Factory session) and make deleting a deliberate act at a keyboard; they do not stop a
determined wrapper that supplies a pseudo-terminal and the `y`. The harness's permission prompt is
the backstop: `Bash(agtk backlog labels sync*)` does not match a command wrapped in another
program, so in default permission mode that prompt still catches it. A Factory still applying a retired label by name fails once it is deleted.

- **Kind:** `agtk:initiative`, `agtk:feature`, `agtk:backlog-item`, `agtk:deferred`. Every issue
  the flow writes carries exactly one. An open issue with a state label and no kind label is read
  as a backlog item, so items written before the kinds existed stay on the backlog. `agtk backlog
  list` skips Initiatives, Features and deferred findings, and `agtk backlog verify` refuses them
  as `not-a-backlog-item`. `agtk:deferred` marks the issue a review finding is deferred to
  (ADR 0048); an existing backlog item a finding is deferred to carries it beside
  `agtk:backlog-item` and stays on the backlog.
- **Severity:** `agtk:severity-red`, `agtk:severity-amber`, `agtk:severity-green`. An issue
  carrying `agtk:deferred` carries exactly one, the severity of the finding deferred to it.
- **State:** `agtk:blocked`, `agtk:queued`, `agtk:in-progress`, `agtk:built`, `agtk:in-review`,
  `agtk:failed`, `agtk:needs-human`. An item carries at most one. `agtk:built` says the item is
  built and pushed and waits for its turn to open a pull request ("A stacked run"). On a pull request, `agtk:needs-human` says the
  review loop waits for its owner's answer ("When the loop asks you").
- **Flags:** `agtk:stub` (a goal and nothing to implement) and `agtk:needs-info` (a body that
  leaves something open). Verify refuses both.

A kind label never grants trust: anybody with triage access can apply one, and trust rests on
`agtk:queued` and the body's authorship (ADR 0028). It can only make `verify` refuse (ADR 0032).

## Stage one: `/plan-initiative`

Refuses to run on the default branch. Each item's body names only the `Source:` branch its work
starts from; `implement-backlog-item` picks the work branch itself and records it in the item's
progress comment. Creating a branch for you would be choosing where your work happens.

**It never reads the codebase.** That is the point of putting it on opus — you are paying for
judgment, not for file reads. Every question is delegated:

- *Why is this built this way? What breaks if I change X? Has this been tried?* → `memory-explorer`,
  which consults the repo's memory store before exploring.
- *Where is X? What calls Z? What is in module P?* → the built-in `Explore` agent, with
  `model: haiku` passed on every call.

A survey that needs synthesis is an understanding question however it is phrased. "List the
adapters" is a listing; "how do the adapters differ, and which would this break" is not.

Then it settles the open decisions with `settle-decisions`, drafts, and hands the draft to `plan-reviewer` on fable —
a model that did not write it. The reviewer returns findings and **cannot edit**: a reviewer able
to edit returns an improved plan, and an improved plan is indistinguishable from an approved one.
One of the things it checks is whether the plan's evidence looks like it came from reading the
code directly rather than from delegation.

You see one final plan, and you see it through `ExitPlanMode`: the command enters plan mode only
once the plan is final, after the review, so whatever you have hooked onto plan approval — a
plan-review tool — sees the plan you are approving. It never asks for approval
in the conversation instead. Approve it, and it goes onto the backlog. With `AGTK_ASK_TOOL` set,
the plan goes through the question tool instead.

`settle-decisions` updates `CONTEXT.md` and writes ADRs as decisions settle; the command may read
and edit those documents and no other file. Nothing this session does is ever implemented from
this branch, so once the plan is approved it opens a pull request with those documents alone,
rather than leaving them in a worktree nobody will commit from.

### Putting the plan on the backlog

- **The Initiative** — the issue the argument named, or one the command creates. Its body opens
  with a summary of the Initiative alone, then the request, the decisions that span Features and
  the order they land in, and goes through `issue-diagrams` like every other body.
- **Each Feature** is written through `write-feature`, which owns a Feature's body: behaviour, who
  it is for, acceptance criteria, what is out of scope. It names no files and no tasks.
- **Each Feature's items** are stubs, created through `detail-backlog-item`: a goal and the
  `Source:` line, blocked by the stub before them and labelled `agtk:backlog-item`, `agtk:stub` and
  `agtk:blocked`. When one Feature needs another first, its first item is blocked by the other's
  last, so the Factory enforces the order.

`agtk` writes only the repository's `agtk:*` labels, through the sync above; every issue, link and
label on an issue is written through `gh`. A second run
on the same Initiative reuses the Features and items whose titles match and duplicates nothing.

**Nothing is queued.** `agtk:queued` is the act that vouches for an item's body (ADR 0028), so a
session that queued what it had just written would be vouching for its own text. No planning
command and neither writing skill ever applies it, and a stub is never queued while it is a stub.
Dropping `agtk:stub` is what releases an item: from then on a Factory may queue it.

### Mockups

A Feature that touches a screen carries a **Mockup** of each one. `write-feature` makes them in
Penpot through its MCP server, or as SVG when Penpot is not connected, and **shows them to you
before anything reaches GitHub**. With `AGTK_ASK_TOOL` set, where you cannot open the session's
files, it pushes the images to the `mockups` branch first and asks through that tool with their
permalinks. Pictures you do not approve stay in the branch. The images then go in
`<slug>-<8 random hex digits>/` and the body carries their permalinks from the start; without the
variable they go in `<feature number>-<slug>/`.

Penpot is the editable source and is never authoritative. Its PNG exports are committed to the
unprotected orphan branch `mockups`, which the skill pushes to directly, and the Feature's body
embeds each by a permalink pinned to a commit. The body is the work and its hash is what the
Factory verifies, so a picture pinned to a commit is covered by it where a link to a Penpot file
is not. The branch is never force-pushed or deleted: a permalink is valid only while its commit
stays reachable. An item that builds a screen lists the same permalink in its **Screens** section.

## Stage two: `/detail-feature`

Takes a Feature and writes every item under it in full: the plan, the tasks, the files each task
is expected to touch, a `routine` or `intricate` rating for each and the verification. It follows
`/plan-initiative`'s discipline — never reads the codebase, settles its decisions, has its draft
reviewed, submits one plan through `ExitPlanMode`, opens a pull request with the documents it
changed — and the approval of that plan stands for every item it then writes through
`detail-backlog-item`. It may propose a different cut: an item split, merged or added. Items it
drops are reported and never closed, and an item already carrying `agtk:queued` or `agtk:built` is
left as it is.

After it, every item of the Feature is a backlog item and not a stub: the blocked-by links keep each
item waiting for the one before it, and a Factory can pick them up one after another.

`detail-backlog-item` also does one item on its own: on an item carrying `agtk:stub` or
`agtk:needs-info`, it settles what is open with `settle-decisions`, has the body reviewed by
`plan-reviewer`, submits it through `ExitPlanMode` and writes it once you approve. `agtk:needs-info` is how an implementing session sends an item back when the body leaves
something it needs open, or when an earlier item's work made it stale.

## Starting an item

An item starts one of two ways:

- **You run it.** Add `agtk:queued`, then run `/implement-backlog-item owner/repo#N` in a fresh
  session, or after `/clear`. The planning command's opus has ended there, so the session runs on
  the sonnet default.
- **The Factory runs it**, wherever one watches the repository. It queues a detailed item that has
  no open predecessor and no state label but `agtk:blocked`, with no person reading the body first,
  and it also takes an item you queued. In a stacked run an open predecessor does not hold an item
  whose pull request is in the stack, and a built item is queued again when its turn comes. Its **Dispatcher** starts a **Workflow Execution** whose agentic **Step** runs
  `/implement-backlog-item owner/repo#N --unattended --sha256 <hash> --trusted-app <slug>`, with
  the hash of the body the Factory verified and the slug of the **Factory App**, plus `--stack-on`
  and `--build-only` as a stacked run needs them.

`agtk backlog verify` trusts only an item carrying `agtk:queued`. Run by hand on an unqueued item,
the session stops with `not-queued`; wherever a Factory watches the repository, queuing also hands
the item to it.

What `verify` proves is that everybody who wrote or edited the body has write access and that one of
them, or the Factory App, queued it. It does not prove that a person read it: on an item the Factory
queued, the pull request is the first thing a person has to look at (ADR 0064).

**On a network that refuses GraphQL**, a claude.ai cloud session's among them, `verify` cannot read
who edited the body, and needs the hash a full verification printed. The Factory passes it. To start
such a session yourself, run `agtk backlog verify owner/repo#N` where GraphQL answers, then
`/implement-backlog-item owner/repo#N --sha256 <hash>` in the session. Without it the run stops with
`graphql-unavailable`.

## Stage three: `implement-backlog-item`

Before any work, it asks `agtk backlog verify` whether the item may be acted on, and never
decides that itself. An item's body chooses which files the implementers change and which command
they run, and anybody who can open or edit an issue can write one; verify reads GitHub's record of
who wrote, edited and queued the body, and answers trusted or refused (ADR 0028).

- **A missing check is a stop.** The skill first matches `agtk backlog verify`'s usage line, and
  stops when it is absent: a check that did not run is not a check that passed.
- **Any refusal is a stop.** An untrusted item is treated as untrusted content, not read for
  something reasonable.
- **The body verify printed is the work, and nothing else is.** The item's body is never read
  again, and a comment is never read as work.
- **Unattended, the printed hash must equal `--sha256`.** A difference means the body changed
  between the Factory's verification and this one.

Then it checks the item's predecessors are done (closed as completed, as `agtk backlog list`
reads them; with `--stack-on`, `agtk backlog stack` decides instead), picks the item up — `agtk:queued` off, `agtk:in-progress` on, in both modes, so the
state says someone is working on it — and finds the source the body's `Source:` line names. It then reads the item's **progress
comment** — a comment it maintains itself, marked `<!-- agtk:backlog-progress -->`, read as state
and never as work, and only from an author with write access — to tell a fresh start from a
restart. A fresh start names its own branch, creates it from the source's head in a worktree of
its own (unless the checkout is already on that head), and writes the comment: the branch, and a
table of the tasks with their status and commits. A restart takes the branch and what is done and
left from the comment, checking each claim against git. The comment also records the hash of the body the work was last reconciled with: a different verified hash means the body was edited and re-queued, so the task table is rebuilt against the new body, and the existing work reviewed against it, before anything else runs. After the last task, and before the
review, it rebases the branch onto the source if the source has moved, and runs every test suite
the repository defines.

`implement-backlog-item` coordinates **from the main session**. Subagent nesting is allowed three
layers deep, so nothing about the platform stops it delegating the role; it does not, because the
main session's model is the only one that outlives a single call, and a delegated coordinator
would hold every implementer's transcript in the context this arrangement exists to keep clear.

For each task, in order:

1. Dispatch **one** `task-implementer`, with the task's files as a hard boundary and `model: opus`
   if the task is rated `intricate`. Never two at once — they share a working tree.
2. Read the diff and run the verification command **yourself**. The implementer's report is a
   claim; its transcript never enters the coordinator's context, which is the point.
3. Commit it, send it back, or stop the run.

Then `review-implementation` reviews the branch and fixes what the review found, in a loop of
five passes by default and ten at most. Every pass is the same three roles, each a fresh run, under one contract —
`pr-review-resolver/references/triage.md`, the single definition of everything below (ADR 0043):

- **The reviewer** is one run of `agtk code-review` (the built-in panels hold a single `unified`
  reviewer, with a `security` reviewer beside it when the change carries a risk signal; custom
  manifests may still name an attacker, a validator or a judge). It files findings and nothing
  else. Pass 1 reads the whole branch — the only independent reading it gets, since the
  coordinator that accepted each task's diff is the same model that wrote the acceptance. Every
  later pass reads only the fix commits of the pass before it, and the reviewer is never handed
  what an earlier pass found or dismissed, so a dismissed finding is not raised again.
- **The Fixer** triages every RED and AMBER finding against the code: fix, dismiss with cited
  `path:line` evidence, or escalate. A finding is worth fixing when something reaches it in the code
  as it ships and somebody loses by it; one that is not is dismissed, whatever its scenario would
  damage (ADR 0063). So is one that needs two or more unlikely conditions at once, unless it would
  breach security or lose or corrupt data; those conditions are the reason given (ADR 0068). An escalation never waits for a person: a small local fix is
  applied, and anything else goes to a fresh run that tries to reproduce the failure — reproduced,
  it is fixed with the reproducing test kept; not reproduced, it is dismissed. A finding
  whose scenario would breach security, lose or corrupt data, or fail silently is never dismissed as
  yielding nothing (whoever can write the input already holding what the failure gives). The one exception is a
  `security:prompt-injection` finding: never dismissed or fixed, it is left for a person, and the
  loop ends **left for a person** rather than clean while one stands. A fix goes through the
  mechanism the repository already has for its concern, and removing the behaviour is escalated,
  never a fix. Fixes land one implementer at a time,
  one commit per finding. A GREEN remark is not triaged, but the ledger records each one so the
  loop's account counts it per pass. Once the pass's fixes are recorded and another pass remains,
  the Fixer fixes the small, certain, behaviour-neutral ones (a comment, a doc line, a typo, an
  unexported name) so that pass reviews them; any other GREEN remark is left. The sweep runs after
  the pass is recorded, so the ledger keeps a swept remark as left, and the report names its
  commit.
- **The Dismissal check** re-reads every dismissal once, before the loop may call the branch
  clean, and before it ends capped or stalled. Its verdict is final: an overturned dismissal is fixed, and the fix is read by the next
  pass. One that repeats a risk the owner accepted goes to the owner instead when the check only could not
  tell the two apart (ADR 0071).

The run state lives in a **ledger** outside the worktree, one per phase, so it is never part of the
change or shown to a reviewer, and it survives a session restart: a restarted run resumes where the
ledger says, and a lost one restarts its phase at pass 1 and says so. This phase's ledger is a file
in the git directory, which no other clone sees. A checker compares each
pass's triage with what git shows before the pass is recorded; a pass it refuses stays
open, is corrected and is recorded again, with what it validly judged held as first given. After
three such refusals, or when a commit a refused pass covered has left the history, the phase is
**rejected**.

The loop is **clean** when a pass leaves nothing to fix — it found nothing, or dismissed all it
found — and the Dismissal check has agreed. It is not clean when it **stalls** (a decided fix
landed no commit), is **capped** (the last pass the cap allows, five by default, still landed fixes nobody reviewed), reaches
**no verdict** (the review could not look), is **rejected**, leaves a finding **carried** (its
redesign did not close it) or ends **left for a person**. None of them stops the run: **the pull request
always opens**, and its first review posts what the loop left open as findings like any other, with
what was tried (ADR 0068). What still stops the run before it is a failing test suite, an unmet
predecessor or a refused push. The report then says the review is not clean and carries the loop's own
account, `agtk code-review loop report --phase local`.
The report carries every pass's findings and cost, every dismissal with its evidence and its
check verdict, and each escalation's outcome.

Then `open-pr`: documentation for the modules touched, durable findings staged into the memory
store's `candidates/`, push, `gh pr create` with the item's conventional title and its `Closes`
lines, and a review posted to the pull request — which the review manifest puts on the other
provider's reviewer, so the change is read by a model trained differently from the one that
reviewed it locally.

That review is pass 1 of `review-pull-request`, the **PR phase**: the same contract, with a
ledger of its own on the branch `agtk-state` of `origin`, so any clone can go on with the loop
(ADR 0067). A step begins and is recorded only when HEAD is the branch's head on GitHub, one that
another machine got ahead of is refused, and one that cannot reach GitHub stops.
`pr-review-resolver` plays the Fixer on every open thread — agtk's, bots' and
people's — and replies on each: the commit that fixed it, a dismissal as `agtk: false positive:
<reason>` once the Dismissal check has agreed with it (one that repeats a risk the owner accepted carries no
such marking, so it still blocks approval), or a direct answer. Fixes are pushed before
their pass is recorded, and the next pass reviews only what that push changed. An unattended `implement-backlog-item` run passes
`--checked-authors` down through `open-pr` and `review-pull-request`, and the loop then works
only threads whose every comment is from a checked author: the review App, an account with write
access, or the loop's own. A thread holding any other comment ends the loop as an **unchecked
thread**, linked and never read, and a review summary or conversation comment from an unchecked
author is left unread and listed. A resumed pull request's loop follows the same rule.

The cap and a stall end a PR phase's reviews, never its replies (ADR 0061). A PR phase that ends
stalled, capped or left for a person still runs the Dismissal check, answers every thread, and
posts one comment on the pull request, marked `<!-- agtk:loop-report pr -->` and updated in
place: the outcome, each pass's RED, AMBER and GREEN findings and how they ended, the unreviewed
commits, the dismissals and deferrals with the check's verdicts, and what the owner can run next,
such as answering the loop's question or `agtk code-review loop raise --phase pr --max <n>`. Stalled and capped then go on to make
the pull request mergeable, and the closing report says the review is not clean and links that
comment: you decide from it whether to merge as it stands or give the loop more passes, after which running
`review-pull-request` again takes the next pass. Left for a person, no verdict, rejected
and an unchecked thread stop the run with the pull request open and not ready. Unattended, no verdict
and an unchecked thread label the item `agtk:needs-human`; the other two ask you on the pull request.

### When the loop asks you

Some decisions are the owner's: a bug whose redesign failed or that the last pass left unfixed, a step
whose reports were refused three times, text that reads as an instruction to the reviewer, and whether
a loop that used all its passes gets more. The loop
runs `agtk code-review ask --pr <N>`, which posts one **Owner question** ([CONTEXT.md](../CONTEXT.md))
per decision as the review App and labels **the pull request** `agtk:needs-human`; the item stays
`agtk:in-review`. The question about more passes is only an offer: nothing waits for it and it adds no label.
It is asked when no other question is, and not once ten passes are taken. To leave the change as it stands,
resolve its thread.

Reply on the question's thread, from any account that can push, with one of the lines it offers:

| Reply | Offered for | What happens |
|---|---|---|
| `agtk: defer` | a bug | an issue is opened for it, the commits that tried to fix it stay, and the loop goes on |
| `agtk: direct <how>` | a bug, while two of the ten passes are left | one attempt at the fix you describe and one more review pass, then you are asked again if it failed |
| `agtk: more` | a refused step | the step is tried again; one whose start a rewrite of the branch removed is dropped |
| `agtk: more` | a loop that used all its passes | up to two more, never past ten: one reviews the commits no review has read, one what that changes |
| `agtk: cleared` | text addressed to the reviewer | it is recorded as harmless |
| `agtk: stop` | any | the loop ends, the pull request stays open and the item is labelled `agtk:failed` |

Then run `review-pull-request` or `/implement-backlog-item` again. It starts with
`agtk code-review answers --pr <N> --apply`, which reads the newest reply that counts, writes its effect
to the loop's ledger and takes the label off once no question waits. Without `--apply` it only says what
it would do. A reply from an account whose write access cannot be confirmed is listed and not applied. The
label is only a signal: taking it off by hand changes nothing. With a person in the session, the loop asks
there too and posts the choice as the reply.

Only the newest question about a bug takes an answer, and it takes what the loop can still do when you
reply: once no pass is left for a direction, `agtk: direct` is refused and you are asked again with
what is left. When the branch's history is rewritten the review starts over, and answers from before
that are not used again, except `agtk: stop`, which stands. The loop does not run on a pull request from a fork.

**To approve after `agtk: defer` or `agtk: cleared`:** wait until the finding's own thread names the
issue (for `cleared` there is none to wait for), resolve that thread and the question's, then run
`agtk code-review approve --pr <N>`. If the head has commits no review read, run
`agtk code-review run --pr <N>` first. A bug you were asked about keeps blocking approval until you
answer, even when both threads are resolved. The Fixer's own **Deferral** is not an answer.

**The loop never resolves a thread, never approves and never merges. You resolve the threads.**
Resolving is where you agree with the agent's fix or with its false-positive call, and
`agtk code-review approve` refuses until you have. The closing report lists every dismissal the
agent made, with its evidence, and every thread waiting for you.

Then the coordinator makes the pull request mergeable. It hands the wait to
`agtk pr wait <owner/repo#N> --json`, run in the background, and wakes once on its exit code
(ADR 0029): the command polls every 5 minutes, reading the head's checks and statuses, lydite's
results comment as detail (in a repository with a `.lydite/` directory), the unresolved
review threads and the loop's open questions, which it reads from `agtk-state` through GitHub's
API. So a two-hour wait costs the session no model turns. On "action needed", which the command reaches once no check is still running, the
coordinator fixes on the branch whatever it names — a failed check or ❌ lydite row through a
fresh implementer, a waiting thread through `pr-review-resolver` under the same triage
contract — pushes, and runs the wait
again. Lydite green or a referral is done, red is fixed even where lydite is not a required
check, and `lydite/referral` is the only check allowed to stay pending. Exit 9 means nothing is left to act on
and a question waits for you: the run applies the answers given by then,
and with none to apply it stops there and reports the question's link. It merges the source into the
branch, never rebases it, when the repository requires a current branch, except while a stacked
pull request's base is not the source ("A stacked run"). The one cap is 2 hours since the latest push: each run of
the wait carries its own `--cap 2h`, so each push restarts it, and the same check failing again
after a fix aimed at it stops the run. A session where `agtk` finds no token in `GH_TOKEN`, `GITHUB_TOKEN` or `gh`'s stored login, as a
cloud session may, polls for itself on the same rules. Reaching the cap with anything else pending
or failing, a repeated failure, or a PR review loop that stopped (left for a person, no verdict,
rejected, stopped by your answer, an unchecked thread) stops the run: the pull request is open, and
the work is not done.

**The pull request closes the item.** Its body carries `Closes #<item>`, and on the Feature's
last item — the Feature's only open sub-issue — `Closes #<feature>` as well, and on the
Initiative's last Feature `Closes #<initiative>` too, so each level closes when its last child
merges with nothing else needed. In a stack, the top pull request closes the Feature: an open
sibling whose pull request is below it does not keep the Feature open. The skill never closes an issue itself, and never merges.

Only on a clean run does it **flag the items its work made stale**. Items are detailed ahead of
the work, against the code as it stood then, so what this item changed may make a later item's
body wrong. The session judges that from this item's verified body and what it changed, never
from the later item's own text, which nobody verified, and adds `agtk:needs-info` to each item it
finds contradicted, touching nothing else. `detail-backlog-item` takes it from there. It writes no
other item's body, and it queues nothing.

### Interactive and unattended

The steps are the same. Interactive, a person is present: the skill waits for a yes before moving
the branch, reports every stop in the session, and never comments on the item or changes a label
beyond the pickup swap, `agtk:needs-human` at a stop after it and `agtk:built` with `--build-only`.
Unattended (`--unattended`), nothing waits for a yes, every task is pushed once committed, and
**every stop is a comment on the item plus a label** — `agtk:failed` when the run broke before a
pull request existed or you answered `agtk: stop`, `agtk:needs-human` when it reached a question only a person can answer,
`agtk:needs-info` when the body left open something it should have settled — with `agtk:queued`
and `agtk:in-progress` removed so the item is not dispatched again. An interactive stop after the
pickup leaves the item `agtk:needs-human` too, so the Factory does not take it for a ready one, and a
person re-queues it. A run that opens its pull request
leaves the item `agtk:in-review`.

With `AGTK_ASK_TOOL` set, a stop marked `ask` under `With a question tool` in the
["Every stop" table](../.agentic-toolkit/catalog/skills/implement-backlog-item/references/stopping.md#every-stop)
is asked through that tool before it is taken, in either mode, and the run waits for the answer. An
answer that goes on continues the run; otherwise the stop is taken as above.

## Several pull requests

A Feature is one pull request unless its plan states why it needs more. The plan approved through
`ExitPlanMode` states how many Features it has and how many pull requests, and gives the reason for
every pull request past a Feature's first: behaviour that stands by itself, a risk a reviewer wants
to look at or revert apart, or more than one sitting's review. Such a Feature names its items in
landing order, and each is one backlog item, blocked by the item before it:

```
item 1  →  owner/repo#42   in full    no predecessor
item 2  →  owner/repo#43   in full    blocked by #42
item 3  →  owner/repo#45   in full    blocked by #43
```

A session started on an item whose predecessors are not all done stops and names them, unless
`--stack-on` puts their pull requests below it ("A stacked run"). Because
every item is detailed before the first is built, the
Factory can take the items one after another. The pull request for item 3, the last, closes the
Feature too, and the last Feature's last item closes the Initiative.

## A stacked run

An item can start on work that has not merged. A Feature's pull requests then form one GitHub stack
(ADR 0069): the lowest targets the source branch, and each other one the branch of the pull request
below it. The items of a wave are built side by side and join the stack one at a time, so the
repository has to have GitHub stacks.

Two options of `implement-backlog-item` make a run stacked. They come only from the text that starts
the session, and they can be combined:

- **`--stack-on <PR number>`** builds on that pull request's branch and joins its stack. `agtk backlog
  stack owner/repo#N --stack-on <PR>` decides whether the item may, and on which branch: it refuses a
  fork, a pull request closed without merging, and a predecessor that is neither completed nor has
  its pull request at or below the named one. A pull request no review has read, or one a review
  flagged, does not refuse it: naming it is your decision to run its work. An item's pull request is recognised by its branch,
  `feat/backlog-<number>-…`.
- **`--build-only`** ends after the push, with the item `agtk:built` and no pull request.

**Before its turn**, an item is built with `--build-only`, and with `--stack-on` when it depends on
work already in the stack. The session tests and reviews the branch, pushes it and marks the item
`agtk:built`. Unattended, it comments on the item with the review's outcome. A review that is not
clean does not stop it, except one left for a person over a suspected prompt injection.

**When its turn comes**, a second session is started with `--stack-on` and the number of the pull
request below. It moves the item's own commits, and no others, onto that pull request's branch, runs
every test suite, reviews the whole change again, opens the pull request and adds it to the stack
before the posted review. The review compares with the branch below and takes its rules from the
branch the stack lands on. While the base is not the source, nothing is merged into the branch: when
it falls behind or conflicts, the run stops, and you use **Rebase stack** on the pull request's page
and start the item again.

**By hand**, with items 42 and 43 and 43 blocked by 42:

```
/implement-backlog-item owner/repo#42                              opens pull request 50
/implement-backlog-item owner/repo#43 --stack-on 50                builds on 50, opens and joins the stack
```

To build 43 and open it later, give the second command `--build-only` too, then start it again with
`--stack-on 50` alone. Add `agtk:queued` before each start, since a session takes the label off when
it picks an item up. Give `--stack-on` again on every restart of a stacked item: the progress comment
records where the item's commits start, not which pull request to build on.

**The Factory's `agtk` has to know `agtk:built`** before the Factory starts anything with
`--build-only`: one that does not reads a built item as ready.

## Where it ships, and the model it sets

The flow is in the `default.yaml` stack. Extending that stack is all that is needed:

```yaml
extends:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
```

**That stack sets the session's default model to sonnet.** It is what makes the split hold
between the planning and the implementing sessions: the planning commands raise their own session to
opus for their duration, and the session that implements — after `/clear`, fresh, or started by the Factory — lands on this
default rather than on whatever it was before.

The setting reaches every session in the repo, not only the ones running this flow, and settings
merge shallow last-wins with no diagnostic saying a key was taken — so a consumer whose default
was opus will find it is now sonnet, silently, on their next `agtk sync`.

To keep your own default, set `model` in a settings definition of your own. Your entry-point
stack's entries always win last:

```yaml
# .agentic-toolkit/manifest.yaml
settings:
  - ./my-settings/model
```

The flow does not depend on the setting. The planning commands raise themselves to opus from any default,
and the implementing half runs correctly on whatever the session default is — it simply costs
more when that default is dearer than sonnet. The setting is an optimisation, not a requirement.

## Using the pieces on their own

None of them requires the others:

- **`detail-backlog-item`** — detail one backlog item that carries `agtk:stub` or `agtk:needs-info`,
  or run out of context halfway through something and save your place as an issue any session can
  take up. The plan-shaped fields are optional; an item with a goal, the `Source:` line, the state
  and the next steps is a backlog item.
- **`write-feature`** — write one Feature with its mockups and its stub items.
- **`implement-backlog-item`** — run any backlog item, by `owner/repo#N`, once it is queued.
- **`review-implementation`** — review any branch, triage what the review finds, and fix it in a
  loop until clean.
- **`open-pr`** — ship any finished branch, with the documentation and memory steps.

`wrap-session` also keeps its own entry point. `open-pr` dispatches the same
`wrap-session-reviewer` agent with the branch's commits as the scope; `wrap-session` asks you
which scope, because a session being wrapped is not always a branch being shipped.
