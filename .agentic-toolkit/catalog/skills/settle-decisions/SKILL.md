---
name: settle-decisions
description: Settle every decision a plan or design leaves open by interviewing the user one question at a time, with a recommended answer for each, stress-testing against the domain model and updating CONTEXT.md and ADRs inline. MUST be used before presenting any plan for approval (before ExitPlanMode), and whenever the user says "challenge this" or asks to stress-test a design. Use proactively when a plan has ambiguous decisions, trade-offs or unstated assumptions.
requires:
  - instructions/caller-named-tools
---

# Settle decisions
Interview the user relentlessly about every aspect of the plan or design until you reach shared understanding. The goal is to surface unstated
assumptions, force trade-offs into the open, and leave nothing implicit before committing to a course of action.

## How to interview

1. Build a mental model of the decision tree: list every branch, assumption, and dependency in the plan.
2. Walk the tree top-down, resolving parents before children — a question's answer often eliminates whole subtrees.
3. For each open question: state it clearly, give your recommended answer with the reasoning behind it, then wait for the user to confirm, override, or refine. Read [APPROACH-SELECTION.md](APPROACH-SELECTION.md) before giving any recommended answer: it says what may and may not weigh in it, including that recorded decisions and the user's pushback do not make a recommendation.
4. **Ask one question at a time. Never batch.** Batching collapses the dialogue and lets ambiguity hide.
5. **If a question can be answered by exploring the codebase, explore it instead of asking.** The user's time is more expensive than yours.
   When the session running the interview delegates its reading to subagents rather than reading the code itself, the exploration goes through
   those subagents too.
6. Continue until every branch is resolved or the remaining branches are explicitly deferred.

## Domain awareness
During codebase exploration, also look for existing documentation:

### File structure
Most repos have a single context:

```
/
├── CONTEXT.md
├── docs/
│   └── adr/
│       ├── 0001-common-logging.md
│       └── 0002-merge-common-blocking-and-reactive.md
└── src/
```

If a `CONTEXT-MAP.md` exists at the root, the repo has multiple contexts. The map points to where each one lives:

```
/
├── CONTEXT-MAP.md
├── docs/
│   └── adr/                          ← system-wide decisions
├── modules/
│   ├── industries-commons/
│   │   ├── CONTEXT.md
│   │   └── docs/adr/                 ← project/module specific decisions
│   └── industries-settings-api/
│       ├── CONTEXT.md
│       └── docs/adr/
```

Create files lazily — only when you have something to write. If no `CONTEXT.md` exists, create one when the first term is resolved.
If no `docs/adr/` exists, create it when the first ADR is needed.

## During the session

### Challenge against the glossary
When the user uses a term that conflicts with the existing language in `CONTEXT.md`, call it out immediately.
"Your glossary defines 'cancellation' as X, but you seem to mean Y — which is it?"

### Sharpen fuzzy language
When the user uses vague or overloaded terms, propose a precise canonical term. "You're saying 'account' — do you mean the Customer or the User?
Those are different things."

### Discuss concrete scenarios
When domain relationships are being discussed, stress-test them with specific scenarios. Invent scenarios that probe edge cases and force the user
to be precise about the boundaries between concepts.

### Cross-reference with code
When the user states how something works, check whether the code agrees. If you find a contradiction, surface it:
"Your code cancels entire Orders, but you just said partial cancellation is possible — which is right?"

### Update CONTEXT.md inline
When a term is resolved, update `CONTEXT.md` right there. Don't batch these up — capture them as they happen.
Use the format in [CONTEXT-TEMPLATE.md](CONTEXT-TEMPLATE.md).

`CONTEXT.md` should be totally devoid of implementation details. Do not treat `CONTEXT.md` as a spec, a scratch pad, or a store for implementation decisions.
It is a glossary and nothing else.

### Offer ADRs sparingly
Only offer to create an ADR when all three are true:

1. **Hard to reverse** — the cost of changing your mind later is meaningful
2. **Surprising without context** — a future reader will wonder "why did they do it this way?"
3. **The result of a real trade-off** — there were genuine alternatives and you picked one for specific reasons

If any of the three is missing, skip the ADR. Use the format in [ADR-TEMPLATE.md](ADR-TEMPLATE.md).

## Closing the interview

When every branch is resolved, summarise the agreed plan with all decisions made explicit — including the ones that were originally implicit — and confirm
that `CONTEXT.md` and any ADRs were updated inline, naming each file you changed. Then hand back to whatever comes next: the caller's own steps
when it has them — a review of the draft, say — otherwise plan approval through `ExitPlanMode`, or implementation.

## Keeping the documents

The `CONTEXT.md`, `CONTEXT-MAP.md` and ADR changes you made are the record of the decisions the plan
rests on. When the plan is implemented in this same session, they are committed with that work.
When it is not — the plan goes onto a backlog for other sessions to implement — nothing else will
ever commit them, so once the plan is approved, open a pull request with them and nothing else:

```bash
git status --porcelain -- '*CONTEXT.md' '*CONTEXT-MAP.md' '*docs/adr/*'
```

- Nothing listed: there is nothing to keep, and no pull request.
- On the repository's default branch: commit nothing. Say which documents changed and ask where
  they should go.
- Otherwise commit only those files, by name — never `git add -A`, since anything else changed in
  the worktree is not part of this — push the branch, and open the pull request against the
  default branch with a Conventional Commits title (`docs(context): …` for the glossary,
  `docs(adr): …` when it adds a decision). Its body says which decisions the documents record and
  names the plan's issue by `owner/repo#N`, without a closing keyword; an issue returned through the
  tool `AGTK_FINISH_TOOL` names has no number, so name it by its title and open the pull request
  either way. Write the body to a file and
  pass it with `--body-file`. When the branch already has an open pull request, pushing updates it;
  do not open a second one. The title is never written on a command line, in double or single
  quotes: `$(...)`, backticks and `$VAR` expand inside double quotes, and a `'` in the title ends
  single ones. Write it once, as the commit subject, to `title="$(mktemp)"` through a Bash heredoc
  whose quoted delimiter is fresh and random — generated in a Bash call of its own once the title
  is final, matching no line of it, never a fixed word — and reuse that file for both the commit
  and the pull request.

```bash
default="$(gh api 'repos/{owner}/{repo}' --jq .default_branch)"
title="$(mktemp)"
cat > "$title" <<'<delimiter>'
docs(<scope>): <what the decisions settle>
<delimiter>
git add -- <each changed document>
git commit -F "$title"
git push -u origin HEAD
gh api "repos/{owner}/{repo}/pulls?state=open&head={owner}:$(git rev-parse --abbrev-ref HEAD)" --jq '.[].html_url'
gh pr create --base "$default" --title "$(cat "$title")" --body-file "$body"
rm -f "$title"
```

Where GraphQL is refused, open it with the git instruction's REST form of `gh pr create`. Give the
user its URL. Never merge it. When the plan is abandoned instead of approved, open
nothing: say which documents changed, and leave them to the user.
