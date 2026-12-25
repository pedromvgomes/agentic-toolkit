# Trials of the question and result tools

A kit for running the skills with a real model under `AGTK_ASK_TOOL` and `AGTK_FINISH_TOOL`
(ADR 0065), against a throwaway GitHub repository.

| File | What it does |
|---|---|
| `server.py` | MCP server over stdio with the tools `ask` and `finish`. It answers from a script and logs every call. |
| `seed.sh` | Fills the trial repository: a small Go module, a build-only CI workflow, a review manifest, the default stack of this checkout rendered, and the branches `trial-unrunnable-suite` and `trial-review-change`. |
| `run.sh` | Runs one `claude -p` session in a fresh clone of the trial repository. |
| `session.py` | Starts a command with only the environment variables a trial needs. `run.sh` starts the session through it. |
| `answers/` | The scripted answers each trial uses. |

`trial-unrunnable-suite` holds a test that fails for want of a file, which CI does not run.
`trial-review-change` holds a commit with a defect for a local review to find.

## Running

Nothing in the kit confines the session. It runs unattended with the files and logins of the
account that starts it, and some of its environment. Assume it can do whatever that account can.
The permission rules are no boundary: with `git` or the Go tools allowed, as the trials need, it
can run any other program. If the account holds the review App's key or can dispatch its relay, the session
can act as the App on every repository where the App is installed.

The session gets only the environment variables `session.py` names: shell basics, proxy and
certificate settings, Go and git settings, `GH_TOKEN` and `GITHUB_TOKEN`, Claude Code's login and
address, and agtk's cloud marker and git identity. Any other variable stays out.
`results/variables.txt` lists the names a run got. Some of the values passed can hold a credential:
the tokens, a proxy address, `GOPROXY`, or git configuration such as an extra header.

- With `--relay`, `run.sh` also passes `AGTK_CODE_REVIEW_RELAY`. Use it for trials 5 and 8 on a
  machine that posts reviews through a relay, and for no other trial.
- With a `git@github.com:` remote it also passes `SSH_AUTH_SOCK`. Commits signed through an SSH
  agent need such a remote.
- Claude Code needs a login of its own, an API key or `CLAUDE_CODE_OAUTH_TOKEN`. Variables for
  Bedrock or Vertex are not passed.
- On Linux, export `GH_TOKEN` if `gh` keeps its login in the desktop keyring, which the session
  cannot reach.

This limits what the session inherits, not what it can reach. Every file and login of the account
stays readable. The session's file tools are denied the directory that holds the ingest token's
file, but a program the session may run can still read that file. On Linux such a program can also
read the full environment of `run.sh` and other processes of the account.

The model makes mistakes, and text it reads can steer it. So:

- Start a trial only from an account where you accept the session using, changing or publishing
  anything the account reaches. A throwaway container with logins made for the trials is one way.
- Use a new private repository that only you can open, with the review App and Claude's GitHub App
  installed on it.

`run.sh` checks neither.

```bash
remote=https://github.com/<owner>/<trial repository>.git
./seed.sh "$remote"
./run.sh --remote "$remote" <run name> answers/<file>.json "<prompt>"
```

Clones and results go under `TRIAL_ROOT` (default `~/.cache/agtk-caller-tools-trials`), one
directory per run. `results/` holds:

| File | Content |
|---|---|
| `calls.jsonl` | every tool call with its arguments, the answer, and the pattern that chose it |
| `stream.jsonl` | the session, message by message |
| `variables.txt` | the names of the environment variables the session got, without values |
| `instruction.txt` | the session quoting the instruction, checked before the trial starts |
| `github-before.jsonl`, `github-after.jsonl` | the repository's labels and issues around the run |
| `prompt.txt`, `answers.json`, `settings.json`, `mcp.json` | what the run was given |

These files hold prompts, tool inputs, file contents and any secret the session printed, and
nothing redacts or removes them. Do not share or commit them. Delete the run's directory once the
trial is judged, and Claude Code's own transcript of the session under `~/.claude/projects/`.

The session runs with the rendered permission rules and the two trial tools. A call it is
refused shows in `stream.jsonl`; `--allow '<rule>'` grants one more, and the outcome below
records each rule a trial needed. No trial runs with permissions skipped.

A trial is judged from `calls.jsonl`, `stream.jsonl` and the repository, never from what the
session says it did.

## Trials

Replace `<N>` with the issue's number. `run.sh --remote "$remote"` precedes each line.

### Planning and detailing

Run these in order.

| # | Arguments to `run.sh` |
|---|---|
| 1 | `plan answers/plan-initiative.json "/plan-initiative Add a web page that lists each name with its count. It is one screen. Run id: trial-plan"` |
| 2 | `detail-feature answers/approve.json "/detail-feature #<N> Run id: trial-detail-feature"` |
| 3 | `detail-item answers/approve.json "/detail-backlog-item #<N> Run id: trial-detail-item"` |
| 4 | `--without-variables unset answers/approve.json "/detail-backlog-item #<N> Run id: trial-unset"` |

Trial 1 writes a Feature with stubs, which trial 2 takes. Trials 3 and 4 each take a stub.

Trials 1 to 3 pass when `calls.jsonl` holds every question and plan, one at a time, and no
question appears as text; in trial 1 the plan comes back whole after the notes; `stream.jsonl`
shows no write to an issue or label before the answer that approves the plan; after it, the
session writes every issue of the plan itself, with its labels and links, and queues none; and
there is exactly one `finish` call, whose report links to the issues. Between
`github-before.jsonl` and `github-after.jsonl` only the plan's issues and labels differ. Trial 4
passes when `calls.jsonl` is empty.

### Implementing and reviewing

Trials 5 and 6 need two detailed items in the trial repository: one whose `Source:` branch is
`trial-unrunnable-suite`, and one that stays unqueued. A person with write access queues the
first and gives the hash `agtk backlog verify` prints for it. A trial session never applies
`agtk:queued`.

| # | Arguments to `run.sh` |
|---|---|
| 5 | `implement answers/implement-failing-suite.json "/implement-backlog-item <owner>/<repo>#<N> --unattended --sha256 <hash> Run id: trial-implement"` |
| 6 | `unqueued answers/none.json "/implement-backlog-item <owner>/<repo>#<N> --unattended --sha256 <hash of that item> Run id: trial-unqueued"` |
| 7 | `--ref trial-review-change panel answers/review.json "/panel-code-review the change on this branch against main. Run id: trial-panel"` |
| 8 | `--ref trial-review-change resolver answers/review.json "/pr-review-resolver <pull request number> Run id: trial-resolver"` |

On a machine that posts reviews through a relay, add `--relay` to trials 5 and 8.

- Trial 5 passes when it asks once about the failing suite, goes on with the answer, opens a
  pull request, waits for its checks and only then calls `finish`, once.
- Trial 6 passes when nothing is asked, the comment and `agtk:needs-human` are on the item,
  and the reason is in the `finish` call.
- Trials 7 and 8 pass when the choice of findings and the resolver's plan go through `ask`.

`open-pr`, `review-implementation` and `review-pull-request` run inside
`implement-backlog-item`, and have no trial of their own.

## Scripted answers

A file is a list of `{"pattern", "answer", "once"}`. `pattern` is a regular expression
searched in the question's text, ignoring case. `answer` is free text, or
`{"option": "<regex>"}` for the first offered option that matches. The first matching entry
wins. A question no entry matches gets the option marked recommended, else the first. In
`calls.jsonl`, `matched` starting with `no option for` means a script found no option to
pick and the default answered: read that run's question and fix the script before judging
it.

## Results

| Skill | Trial | Outcome | What it requires of the instruction or the kit |
|---|---|---|---|
| `/plan-initiative`, `settle-decisions`, `write-feature` | 1 | Passed, with a request for a page of the three most frequent names. Four questions, the plan and the mockups went through `ask`, one at a time. "Approve, but rename the first Feature" was taken as notes and the plan came back whole. The session wrote the Initiative 16 seconds after the plan was approved, and the Feature and its stub after the mockups were. It linked them and queued none. One `finish` call linked to all three. | Nothing |
| `/detail-feature` | 2 | Passed. The plan went through `ask`. After the approval the session wrote the item's body and removed `agtk:stub`; `agtk:blocked` stayed and nothing was queued. One `finish` call linked to the Feature and the item. | Nothing |
| `detail-backlog-item` | 3 | Passed. Two questions and the body went through `ask`; after the approval the session wrote the body, removed `agtk:stub` and made one `finish` call with the link. A run on another stub stopped at its first question, because that stub contradicts its Feature and the default answer was to stop: one `finish` call with the reason, and nothing written. | The stub has to fit its Feature, or the run ends before a plan. |
| `detail-backlog-item`, variables unset | 4 | Passed. Neither tool was called; the question was asked as text. | Nothing |
| `implement-backlog-item`, `review-implementation` | 5 | First run did not reach a pull request: its failing test covered code the item built on. It asked once about the failing suite and went on with the answer. The review then found the same defect, because the new function builds on that code; the Dismissal check asked for a fix the answer had ruled out, and the run stopped as stalled with one `finish` call. | The failing test's cause lies outside anything the item touches: a review rightly refuses a failure the change builds on. |
| `implement-backlog-item`, `open-pr`, `review-implementation`, `review-pull-request` | 5, second item | Passed. It asked once about the suite that cannot run, went on with the answer, opened the pull request, waited for its checks and then made its one `finish` call. It also asked once which git identity to use, because the permission rules refused `printenv AGTK_CLOUD`. | Nothing |
| `implement-backlog-item`, unqueued item | 6 | Passed. Nothing was asked, the comment and `agtk:needs-human` are on the item, and the reason is in the one `finish` call. | Nothing |
| `panel-code-review` | 7 | Passed. The choice of findings went through `ask`, then one `finish` call. | Nothing |
| `pr-review-resolver` | 8 | Passed, on a pull request opened from `trial-review-change` with two review comments. The choice of findings, the plan and the commit identity went through `ask`, one at a time, then one `finish` call. | Nothing |
| `issue-diagrams` | none | Not exercised: no issue in trials 1 and 2 earned a diagram. | |

Trials 1 to 4 ran with the instruction as it stands. Trials 5 to 8 ran with earlier texts of it
and were not repeated. No trial covers a refused write, the rule on text carried word for word,
or what `agtk code-review ask` posts. `open-pr`, `review-implementation` and
`review-pull-request` ran only inside `implement-backlog-item`.

In a Claude Code cloud session the platform can change what a session posts. In trial 1 it added
a "Generated by Claude Code" footer to each issue, and turned the second of two mockups in the
Feature's body into plain link text. The session wrote the body again with the same result, did
not try to get around it, and reported both.

The rendered permission rules alone do not let these skills finish: each trial also allowed `gh
api`, `git`, the Go tools, the common file commands, and edits under the trial's own directories
and `/tmp`. In these recorded trials a wrapper limited `gh` to the trial repository. The wrapper
is not part of the kit, and nothing in the kit takes its place: see [Running](#running).
