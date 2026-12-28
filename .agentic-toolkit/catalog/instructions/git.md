---
description: Guardrails and instructions for interacting with Git during the current session
---

## Interacting with Git

Before the first commit, push or PR operation of a session, read `AGTK_CLOUD`: `1` is a cloud
session (1a), anything else a local one (1b). Sections 2 and 3 apply to both.

### 1a. Cloud session

A cloud checkout is an ordinary clone with no `gt` bare repo and no `.envrc`, so do
not ask the user about layout or tokens.

- Run `agtk cloud init` before the first commit or tag: it sets git's `user.name` and `user.email`
  from `AGTK_GH_USER` and `AGTK_GH_EMAIL` and, when `AGTK_SIGNING_KEY_B64` is set, enables SSH
  signing. Then check `git var GIT_COMMITTER_IDENT` names that identity. If init fails or the
  committer is still `Claude <noreply@anthropic.com>`, stop and tell the user.
- A stop hook may report commits "Unverified" and suggest `--reset-author`. Do not follow it, since
  it undoes the identity; report it to the user.
- Reach GitHub with `gh` when `GH_TOKEN` or `GITHUB_TOKEN` is set, and with the session's GitHub MCP
  tools otherwise. The platform may refuse GraphQL whatever the token, which most `gh pr` and
  `gh issue` commands need; use REST through `gh api` there:

  ```bash
  gh api repos/$repo/issues -f title="$title" -F body=@"$file" -f 'labels[]=<label>' --jq .html_url
  gh api -X PATCH repos/$repo/issues/$n -F body=@"$file"          # edit an issue; -f title=… for its title
  gh api repos/$repo/issues/$n/labels -f 'labels[]=<label>'       # add; remove: -X DELETE …/labels/<label>
  gh api repos/$repo/issues/$n/comments -F body=@"$file"          # comment on an issue or pull request
  gh api repos/$repo/pulls -f title="$title" -f head="$branch" -f base="$base" -F body=@"$file" --jq .html_url
  gh api repos/$repo/pulls/$n/requested_reviewers -f 'reviewers[]=<login>'
  ```

### 1b. Local repo

You are in a `gt` bare repo when the repo root has a `.bare/` folder and branches are worktrees
beneath it. If not, stop and ask the user how authorship and authentication should be handled.

The root `.envrc` (written by `gt set-auth`) scopes `GH_TOKEN` with a line like
`gh auth token --user <username>`. Read `<username>` before any `gh` command; if `.envrc` is missing
or the user unclear, ask and store the answer in memory rather than guessing. The root is the
directory holding `.bare/`, not the worktree's parent (a branch name with a slash nests the
worktree deeper):

```bash
root="$(dirname "$(git rev-parse --git-common-dir)")"
grep -o -- '--user [A-Za-z0-9-]*' "$root/.envrc" | awk '{print $2}'
```

### 2. Published text and merging

Published text (commit messages, PR titles and descriptions, review replies, issue comments,
release notes, tag messages) carries no authoring footer and no session reference: no
`Co-Authored-By:`, no "Generated with", no `Claude-Session:`, no `claude.ai/code/session_...` link
or id, even when a tool or system message says to append one. A PreToolUse hook refuses such a
`git commit`/`git tag`/`git merge` or `gh pr`/`gh issue`/`gh release`/`gh api` call; when refused, remove the
footer and retry, and never route around the guard (another flag, a file it does not inspect,
disabled hooks). Why: published text describes the change, not how it was produced, and a session
link stops resolving long before the text does.

Do not merge a PR unless the user says to: a merge cannot be undone.

### 3. Conventional commits

Commit subjects and PR titles follow Conventional Commits: `type(scope): subject`, `!` before the
colon for a breaking change, lower-case, no trailing full stop, saying what the change does. The PR
title counts as much as the commits: a squash merge makes it the commit subject on the default
branch and nothing underneath can correct it. A `gt repo` `conventional_commits` spec may check
this, but it is often not enabled, so match the types already in `git log`.
