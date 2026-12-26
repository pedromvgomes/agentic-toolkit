---
name: open-pr
description: |
  Ship the current branch: update the documentation for the modules it touched, stage what the work taught into the memory store,
  push, open the pull request under the repo's git rules, and put it through a posted panel review that loops until nothing
  is left to fix and every thread is answered. Usable on its own for any finished branch, and the step `implement-backlog-item` forks to once its review loop
  has ended, clean or not. Trigger on "open a PR", "open the PR for this branch", "ship this branch", "raise a pull request", "let's get
  this reviewed".
requires:
  - agents/wrap-session-reviewer
  - skills/panel-code-review
  - skills/review-pull-request
  - skills/write-architecture
  - skills/write-design
  - skills/write-threat-model
  - instructions/git
  - instructions/caller-named-tools
extensions:
  claude:
    argument_hint: "[pr title] [--base <branch>] [--stack-on <PR>] [--checked-authors]"
---

# Open PR

Turn a finished branch into a pull request that has been documented, reviewed and recorded.

The order matters and is not negotiable: everything that changes the branch happens
**before the pull request exists**. Documentation written after `gh pr create` lands outside
the change it describes, and findings staged afterwards belong to a session that has already
ended.

## Arguments

`--base <branch>` names the branch the pull request targets and is compared against. Without it
the base is the repository's default branch. A caller whose work starts from another branch
passes it; every step below that says "base" means this branch.

`--stack-on <PR>` takes the number of the pull request this one is stacked on. It needs `--base`,
naming that pull request's head branch. Step 0 checks it, and section 4 joins the stack once the
pull request is open, before the first review.

## 0 — Refuse the obvious mistakes

Stop, and say which applies, if any of these hold:

- The current branch is the default branch. A pull request needs somewhere to come from.
- `--stack-on` was given and `--base` was not, or the named pull request is not open, has its head
  outside this repository, or has a head branch other than `--base`. This must print
  `["open",true,"<base>"]`:

  ```bash
  gh api "repos/{owner}/{repo}/pulls/<PR>" \
    --jq '[.state, .head.repo.full_name == .base.repo.full_name, .head.ref]'
  ```
- Nothing separates this branch from its base (`--base`, else the default branch). There is no
  change to open.
- A pull request is already open for this branch from this repository. Say so, give its URL,
  and stop — re-reviewing an open PR is `panel-code-review`'s to do directly, and opening a
  second is not a thing to recover from.

  ```bash
  gh api "repos/{owner}/{repo}/pulls?state=open&head={owner}:<branch>" \
    --jq '.[] | select(.head.repo.full_name == .base.repo.full_name) | .html_url'
  ```

  Only a pull request whose head is in this repository counts. A fork can open one whose head
  carries the same branch name; counting it would refuse to open this branch's own.

Follow the repo's git rules for everything below: establish the layout, read the GitHub user
from the root `.envrc` before any `gh` call, and never merge.

## 1 — Documentation, before anything is pushed

Dispatch the `wrap-session-reviewer` subagent with:

- `scope`: `branch_commits` — the commits on this branch that are not on its base.
  This is the only scope that means anything here. Do not ask which scope to use; `wrap-session`
  asks because a session being wrapped might not be a branch being shipped, and this one is.
- `base`: the branch named by `--base`, when one was passed. Omit it otherwise, and the reviewer
  compares with the repository's default branch. Passing the default branch explicitly is harmless.
- `repo_root`: the absolute repository root.
- `session_summary`: one to three sentences on what this branch does, at the level of themes and
  modules touched.

Show what it reports, unedited. If it wrote nothing, say so and continue — a branch that
warrants no documentation change is an ordinary outcome, not a problem.

Then compare the branch with the repository's own documents, each only when it exists. When the
change makes a statement in one untrue, update that statement through its skill, before pushing:

| Document | Check it when the branch changes | Skill |
|---|---|---|
| `docs/THREAT_MODEL.md` | an entry point, a credential, who is trusted, what is logged | `write-threat-model` |
| `docs/ARCHITECTURE.md` | a module, a dependency between modules, an invariant | `write-architecture` |
| `DESIGN.md` | a design token or a shared component | `write-design` |

An update that needs a decision nobody can answer is left out and reported, never guessed. Never
create a document here.

## 2 — Stage what the work taught, before the context is gone

```bash
agtk memory stats --json
```

If `agtk` is missing, the command exits non-zero, or the output carries no `root`, skip this
section entirely and say nothing about it. The repo has not adopted a memory store or cannot
reach one, and inventing a path loses the finding silently.

Otherwise go through what this branch cost you to learn, and stage the entries that are
**durable facts about the codebase** and **can name a file they came from**. Both, not either:

| Stage it | Leave it out |
|---|---|
| The hook's `fail_closed` parses and never reaches settings.json | This branch took three passes to converge |
| Stack self-sufficiency is enforced, so a `requires:` must also be listed | Rebase before pushing |
| Approach X was tried against `resolver.go` and reverted because Y | The tests are slow |

The right-hand column is true and is not a fact about the codebase. A note must carry at least
one anchor, so an entry with no file to point at cannot become one however useful it is —
staging it only buys a rejection later.

One file per finding, at `<root>/candidates/<YYYYMMDD>-<short-slug>.md`, carrying `about`, `saw`
and a body with a pointer for every claim. No `targets` or `verdict`: these are new findings,
not re-checks.

Always wrap `about` in double quotes (escape any double quote inside as `\"`). The front matter
is YAML, and an unquoted colon inside the value (`about: the flag: off by default`) makes the
candidate unparseable, so it drops out of the backlog and is never curated.

After staging, run:

```bash
agtk memory lint
```

It reports every candidate it cannot read, with the file and the YAML error, and exits non-zero
while any remains. Fix what it names before committing.

Then look at what is **already** in `candidates/`. A finding staged before this branch was
written was staged against code that has since moved, and a branch that renames or deletes what
one names leaves a finding that still reads as true. The curator is fed the candidates and the
matching slice of the index and **not the code**, so it has nothing to catch that with: a
candidate naming a symbol you just deleted reads to it exactly like one naming a symbol that is
still there. Promotion writes it into `notes/`, where a wrong claim is most expensive.

You are the last reader who can tell. Rewrite such a candidate to what now holds, or delete it
when the branch removed its subject outright, and say which you did and why. Leaving it is not
the neutral option — it is the choice that lets the false claim through.

This is not an exception to the rule below. `candidates/` is the staging area every producer
writes to, and it is not `notes/`.

**Never write, edit, stamp or delete a note**, and never run `agtk memory anchor` or
`agtk memory index`. `notes/` has exactly one writer and it runs from `/memory-curate`
(ADR 0003). Say in your output that candidates are waiting.

Then record the reads this session made, so they travel with the branch. First check that the
installed `agtk` knows the subcommand. The probe asks for the `fold` help because an older `agtk`
answers `memory hits --help` with the parent `memory` help and exits 0:

```bash
agtk memory hits fold --help 2>&1 | grep -q -- '--check'
```

If that fails, the binary predates it: skip the fold, say so in one line, and carry on. Otherwise:

```bash
agtk memory hits fold
```

It moves the local hit log into one shard under `<root>/hits/` and empties the log. `agtk`
never commits, so the shard is left for the next step.

## 3 — Commit and push

Commit anything the steps above produced, candidates and the hits shard included, as its own
commit, conventional like the rest.

If the memory store was in play, check that nothing under it is left behind:

```bash
git status --short -- <root>
```

It must print nothing. A fold or a staged candidate that was never committed is lost with the
container, so commit what it lists, or say why you did not, before pushing.

Push the branch and set upstream if it has none.

## 4 — Open it

The title is a conventional-commit subject, because squash merge makes it a subject on the
default branch and no commit message underneath can correct it. Take it from the argument if
one was given; otherwise derive it from the branch's commits. The pull request is opened with
`gh pr create --base '<base>'`, naming the base explicitly: a pull request that opens against the
default branch when the work starts from another one carries every commit of the difference.

A branch name is data: git allows `$(...)`, backticks and quotes in one. Write the base as one
single-quoted argument, with every `'` in it written as `'\''`, never in a double-quoted or unquoted
string.

The title is never written on a command line, in double or single quotes: `$(...)`, backticks and
`$VAR` expand inside double quotes, and a `'` in the title ends single ones. Write it to
`title="$(mktemp)"` through a Bash heredoc whose quoted delimiter is fresh and random — generated
in a Bash call of its own once the title is final, matching no line of it, never a fixed word —
and pass it as `gh pr create --base '<base>' --title "$(cat "$title")" --body-file <body>`.

Shell variables do not survive between Bash calls, so once the delimiter's own Bash call has
printed `MMD_<hex>` (generated per the issue-diagrams skill's fresh-delimiter rule, absent from
the title), the block below runs as one Bash call. Written in separate calls, `$title` is empty
and `gh` receives an empty title.

```bash
title="$(mktemp)"
cat > "$title" <<'MMD_<hex>'
<the conventional-commit subject>
MMD_<hex>
gh pr create --base '<base>' --title "$(cat "$title")" --body-file <body>
rm -f "$title"
```

Where GraphQL is refused, the git instruction's REST form of `gh pr create` takes the same title,
base and body file; its call starts with `base='<base>'`, quoted as above.

The body says what the change does and why, and links whatever it closes. When the caller names
a backlog item, the body carries `Closes #<item>`; on a Feature's last slice it also carries
`Closes #<feature>`. The caller says which applies, and this skill does not decide it. The body
carries no co-authorship trailer and no link back to the session that produced it.

Report the URL.

**With `--stack-on`, join the stack now, before section 5**: read `references/stack.md` and follow
it, with `$repo` this repository's `owner/repo`, `$lower` the named pull request and `$new` the one
just opened. Without `--stack-on`, do not read it. When it stops, this skill stops there: the pull
request is open and not reviewed, and the report says so.

## 5 — Review it, posted

Invoke `panel-code-review` on the pull request just opened, with `--no-fix`: fixing is the next
step's, and a question here about whether to fix would stop a run that has nobody to answer it.
Name no panel. The review manifest's defaults put a pull request on its own panel, so the change
is read by a model trained differently from the one that read it locally, and an escalation
rule that fires still applies; a named panel would silence both.

When the branch's local review left findings open, this first review posts them too, each with its
history, and they block approval like any other. A local review that did not end clean is therefore
no reason not to open the pull request. They are read from the local review's ledger, so run this
from the clone that holds it. When the run says on stderr that one could not be added, report it.

This review is pass 1 of the next step's loop and counts against its cap: a second reading, not
a repeat of any local one. Report the posted review's URL, the panel that ran, and how many
RED, AMBER and GREEN findings landed.

## 6 — Converge it

Invoke `review-pull-request <N>`. The review just posted is its first pass: each finding it
posted is triaged — fixed, dismissed with cited evidence, or escalated and settled — every other
thread is answered, the fixes are pushed, and the next pass reads only what they changed, until
nothing is left to fix, the Dismissal check has agreed and nothing is waiting, or the loop stops
for another reason.

When the caller passes `--checked-authors`, invoke `review-pull-request <N> --checked-authors`
instead. The loop then ends with **unchecked thread**, linking each such thread, when an
unresolved thread holds a comment from an author `pr-review-resolver`'s "Checked authors" does
not check, and leaves a review summary or conversation comment from one unread and listed under
**not read: unchecked author**. This skill never
adds the argument on its own; the caller knows whether anybody is there to approve a fix.

Report its outcome as it gave it: the passes, what each cost, what was fixed and how, each
escalation's outcome, every dismissal posted as a false-positive marking with its evidence
(those not worth fixing or of no gain marked so), and the threads waiting for a person to resolve. Anything but
clean means the pull request is open and its review is not clean, so say that, link the
loop-report comment the loop posted on stalled, capped and left for a person, and do not
describe the branch as shipped. Stalled and capped finished their replies, so a caller may go on
with what follows the review; left for a person finished its replies but still stops the caller,
and no verdict, an unchecked thread and rejected did not finish them.

## What this skill never does

It never approves and never merges — approval is a separate act with its own subcommand, and
no flag here reaches it.

It never changes a backlog item's labels or state. A caller that works from a backlog item owns
that bookkeeping, because this skill runs on branches that never had one.
