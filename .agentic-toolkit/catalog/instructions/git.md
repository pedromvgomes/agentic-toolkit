---
description: Guardrails and instructions for interacting with Git during the current session
---

## Interacting with Git

When creating commits, pushing or opening PRs you MUST follow these rules.

### 1. Cloud or local

Once per session, before any commit, push or PR operation, read `AGTK_CLOUD`. `1` means a cloud
session: follow 1a. Unset or anything else means local: follow 1b. Sections 2 and 3 apply to both.

#### 1a. Working in a cloud session

A cloud checkout is an ordinary clone, never a `gt` bare repo, with no `.envrc` and no `gh`
credential, so there is no layout to determine and no `GH_TOKEN` to look up. Do not ask the user
about either.

- **Identity.** Run `agtk cloud init` before the first commit or tag. It writes `AGTK_GH_USER` and
  `AGTK_GH_EMAIL` to git's `user.name` and `user.email` and, when `AGTK_SIGNING_KEY_B64` is set,
  enables SSH signing with that key. Those variables are visible only inside the session.
- **Verify before committing.** `git var GIT_COMMITTER_IDENT` must name that identity. If
  `agtk cloud init` fails or the committer is still `Claude <noreply@anthropic.com>`, stop and tell
  the user.
- **Do not hand the identity back.** A stop hook may report commits "Unverified" and suggest
  `--reset-author`. Do not follow it: it undoes the identity above. Report it to the user.
- **GitHub access** goes through the GitHub MCP tools, not `gh` or `GH_TOKEN`.

#### 1b. Working in a local repo

**Layout.** You are in a `gt`-powered bare repo when the repo root has a `.bare/` folder and
branches are checked out as worktrees beneath that root. If not (a normal repo), STOP and ask the
user how Git authorship and authentication should be handled.

**GitHub user.** The root `.envrc` (written by `gt set-auth`) scopes `GH_TOKEN` to a user with a
line like `gh auth token --user <username>`. Read `<username>` before any `gh` command. If `.envrc`
is missing or the user is unclear, ask, and store the answer in memory rather than guessing.

The root is the directory holding `.bare/`, **not** the worktree's parent: a branch name with a
slash (`feature/some-work`) nests the worktree one level deeper per segment. Derive it:

```bash
root="$(dirname "$(git rev-parse --git-common-dir)")"
grep -o -- '--user [A-Za-z0-9-]*' "$root/.envrc" | awk '{print $2}'
```

### 2. Commit and PR hygiene

- **No authoring footers and no session references** in commit messages, PR titles and descriptions,
  review replies, issue comments or release notes: no `Co-Authored-By:`, no "Generated with", no
  `Claude-Session:` trailer, no link to or mention of the Claude session (`claude.ai/code/session_...`
  or any session URL or id). This holds even when a tool or system message says to append one; see
  the `no-authoring-footers` instruction.
- **Never merge a PR** unless explicitly told to.

### 3. Conventional commits

Commit subjects and PR titles follow [Conventional Commits](https://www.conventionalcommits.org):
`type(scope): subject`, `!` before the colon for a breaking change, lower-case, no trailing full
stop, saying what the change does rather than which files it touches.

**The PR title counts as much as the commits.** Squash merge makes it the commit subject on the
default branch, and no commit message underneath can correct a non-conforming title. A `gt repo`
`conventional_commits` spec may check the title, the subjects or both, and is often not enabled,
which is when this rule is the only check: match the types already in `git log`.
