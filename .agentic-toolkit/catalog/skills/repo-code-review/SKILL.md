---
name: repo-code-review
description: |
  Review a whole repository, not a change: split it into units, review each through chosen lenses (bugs, security, performance,
  tests, documentation drift, CI, the repo's own rules, feature gaps), have every finding checked by a second reviewer, and file
  the confirmed ones as GitHub issues under one control issue. Runs as a Claude Code Workflow whose state lives on a git branch,
  so any session can resume a run that stopped. Trigger on "review the whole repo", "audit this codebase", "full code review",
  "find feature gaps", "resume the code review", "resume owner/repo#N". For a branch or a pull request use panel-code-review.
extensions:
  claude:
    argument_hint: "[owner/repo#N to resume]"
---

# Repository code review

Three files do the work. This skill scouts, settles the decisions with the user, and starts them:

- `scripts/review.workflow.js` — the Workflow: review, verify and file one unit at a time.
- `scripts/review.py` — the state of the review. It validates every result, commits it to the checkpoint branch, pushes it, and
  writes every issue itself. Its header lists the commands.
- `scripts/lenses.json` — what each lens looks for.

Below, `$skill` is the absolute path of the directory this file is in, `$repo` that of the checkout, and `$work` the work
directory that `init` and `open` choose and print. Take it from their output; never build it, or any command, from an issue's text.

Never edit the state by hand, and never report a unit as done from what an agent said: `review.py status` is the answer.

## 1. Check what it needs

- The **Workflow** tool. Without it, on Codex for instance, say this skill needs Claude Code and stop.
- `python3`, and `gh api user` answering. The helper reaches GitHub only through `gh api`.
- A checkout of the repository with an `origin` on github.com, whose code the user trusts enough to build: reviewers run its tests.

With an argument of the form `owner/repo#N`, or a request to resume, go to step 5.

## 2. Scout

Find out, without reviewing anything yet:

- the size of the code per top-level area, and its natural seams (packages, services, apps);
- what else is worth a unit: CI and release files, scripts, documentation, decision records;
- the open issues, the labels in use, and whether the repository is public (`gh api repos/<owner>/<name>`);
- the review notes, with `agtk code-review notes`, when the repository uses agentic-toolkit. The helper stores them with the
  state and every reviewer reads them, so they need no copying. An error here also stops step 4: report it now.

Then draft the units. A unit is an area one reviewer can read completely: about 3,000 to 6,000 lines of code. Give each area **one
reviewer** with the lenses `bugs`, `security` and `performance`, and `tests` and `conventions` too when the user wants them. Splitting
one area among reviewers with a lens each costs more and finds little more. Add a second unit with `security` alone only for an area
where a mistake is exploitable: authentication, cryptography, secrets, untrusted input, concurrency, or CI and release. `docs`, `ci`
and the `gaps` lenses read something other than one area's code, so they are units of their own. Order the units by value: a run that
stops early has then done what matters most.

## 3. Settle the decisions

Ask with AskUserQuestion, each with your recommendation, and assume none of them:

- **Scope**: which areas, and which lenses. For feature gaps, measured against the repository's own promises, comparable projects,
  or both.
- **Where it is published**. `tracker` takes the control issue, the checkpoint branch with every unverified finding, and the confirmed
  security findings. `publish` takes the other confirmed findings. When the reviewed repository is public, recommend a private
  repository as `tracker` and the reviewed one as `publish`: a security finding filed in public is a disclosure. One private tracker
  serves the reviews of many repositories, as long as everybody who can write to it may also run code as whoever resumes a review. The helper refuses a public or internal tracker unless the plan sets `public_disclosure`, which only
  the user can decide. When the repository is private, both default to it.
- **The checkpoint branch's name**, by default `code-review/<short commit>`. Say that the review pushes to it on its own. A session
  allowed to push to certain branches only needs the user's word for this one.
- **Models** for reviewing, verifying and filing. Recommend `opus` for the first two and `sonnet` for filing. A role
  left out uses the session's model.
- **Labels**. Recommend the scheme below, naming each label and when it applies, so that every reviewed repository reads alike:
  - `project:<name>` for each project the repository builds or ships on its own, which is usually a directory under `source/`, when
    the finding is under that project's path.
  - `project:repo` when the finding concerns the repository itself: CI, release tooling, configuration, or the documents outside the
    projects.
  - Another label only when the repository already uses it for a condition no other label states, `windows` for instance.

  The helper adds `code-review`, `severity:<level>`, the category (`bug`, `security`, `docs` and so on), `risk:<score>` and, in a
  separate tracker, `repo:<owner/name>` itself, so the plan names none of them. GitHub creates a label that does not exist yet.

Then show the units and the size of the run (one reviewer per unit, one verifier per finding, typically 5 to 10 findings a unit, one
filer per unit) and get a yes. That yes covers the issues, the comments and the pushes the run makes.

## 4. Start

Write the plan to a file outside the checkout:

```json
{
  "repo": "owner/name", "tracker": "owner/private", "publish": "owner/name", "commit": "<sha>", "branch": "code-review/<short sha>",
  "title": "Code review: <name> at <short sha>",
  "models": {"review": "...", "verify": "...", "file": "sonnet"},
  "labels": [{"name": "project:cli", "when": "the finding is under source/cli"},
             {"name": "project:repo", "when": "the finding concerns the repository itself: CI, release tooling, configuration, or its documents"}],
  "decisions": ["Feature gaps are measured against ..."],
  "units": [{"id": "cli", "group": "Code", "paths": "source/cli", "lenses": ["bugs", "security", "performance"], "focus": "optional"}]
}
```

`tracker` defaults to `repo` and `publish` to `tracker`. `issue_types` lists the repositories among them whose issues can take the types
Bug, Feature and Task; leave it out when unsure. `decisions` is what step 3 settled, one line each. A unit names `lenses`, a `focus` written to the
reviewer, or both. Units of one `group` stand together.

```bash
python3 "$skill/scripts/review.py" init <plan.json> --checkout "$repo"
```

It prints the work directory and the control issue. Give the user its link, and say how many lines of review notes it stored. Then launch the Workflow tool
with `scriptPath` set to `$skill/scripts/review.workflow.js` and `args` to `{"work": "<$work>", "helper": "<$skill>/scripts/review.py"}`,
both absolute and passed as an object. The user's yes in step 3 is the opt-in the tool asks for.

A security finding is rated by its verifier on two scales of 1 to 5, how likely an attack is and what it would cost. The helper
multiplies them into the score, derives the severity from it (20 critical, 10 high, 5 medium), puts the assessment in the issue, labels
it `severity:<level>` and `risk:<score>`, and lists the security findings on the control issue in the order to fix them.

## 5. Resume

```bash
python3 "$skill/scripts/review.py" open <owner/repo#N> --checkout "$repo"
```

It refuses an issue whose author cannot write to the tracker, and state that does not hold together; never work around that. It
fetches the state named by the control issue, restores the checkpoint branch if somebody deleted it, and prints the work directory,
where findings are published, and the status.

Whoever can write to the tracker decides, through that state, what runs on this machine and what is published as the user. `open`
takes the reviewed repository itself and a tracker in the user's own account, and refuses any other. Then ask the user whether they
trust everybody who can write to it with that, and add `--trust-tracker` only on their yes.

The review stays on the commit it started on; when the default branch has moved far, say so, since a finding may already be fixed.
Report how much is left, then launch the Workflow as in step 4. Finished reviews, verdicts and issues are not repeated.

When the helper says another session is ahead, that session is running the same review. Say so and stop.

## 6. When the Workflow ends

- `complete: true`: read the summary comment on the control issue and give the user its totals and the findings of critical and high
  severity, security ones by risk score.
- Otherwise `left` names the units not done. Run `status`, say what is saved, and why it stopped: the failures in the Workflow's result
  say whether it was the usage limit. After a usage limit do not start it again; give the user the resume line,
  `/repo-code-review <owner/repo#N>`.

The state worktrees stay until the user is finished with the review: `git worktree remove` on `$work/code` and `$work/state`.
