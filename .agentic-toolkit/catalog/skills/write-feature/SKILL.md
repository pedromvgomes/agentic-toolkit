---
name: write-feature
description: |
  Write one Feature, the GitHub issue that says for people what one behaviour of the product is and, wherever it touches a screen,
  shows a mockup of every screen, and create the stubs of its backlog items. Makes the mockups in Penpot (or SVG), shows them to the
  user before anything reaches GitHub (with `AGTK_ASK_TOOL` set, pushes them first and asks with their permalinks), and embeds them
  pinned to a commit on the `mockups` branch. Owns the Feature's body format, links and labels; written by /plan-initiative after
  approval; never queues anything. Trigger on "write a feature", "mock up this feature", "put this feature on the backlog".
extensions:
  claude:
    argument_hint: "[owner/repo#N to update] [the initiative's number] [what the feature must do]"
requires:
  # The Feature's body is checked for a diagram before it is posted and for its render after.
  - skills/issue-diagrams
  - instructions/caller-named-tools
---

# Write feature

Write one **Feature** and the stubs of its **Backlog item**s, and nothing else. Its terms are in
`CONTEXT.md`: **Feature**, **Initiative**, **Mockup**, **Backlog item**, **Stub**.

A Feature is an issue carrying `agtk:feature`, a sub-issue of an Initiative. Its body is detailed
for people: behaviour, acceptance criteria, what is out of scope and, for every screen it touches,
a mockup. It names no files and no tasks. A Feature is never queued, never in a state and never
dispatched; it closes when its last item closes.

Read `references/feature-template.md` before writing. It is the body's shape; this file is the
rules.

`agtk` writes only the repository's `agtk:*` labels (ADR 0034): every issue, link and label on an
issue here is written through `gh`, and every `gh` call is written out below. When no authenticated
`gh` is reachable, stop and say so.

## 1 — What this run needs

From the caller, or by asking: the repository, the Initiative's number, the Feature's one-line
goal, its behaviour, who it is for, its acceptance criteria, what is out of scope, the screens it
touches (a name and what each must show), the goals of its items in landing order, and, when the
plan orders this Feature after another, the number of that Feature's last item.

When the argument names an existing Feature (`owner/repo#N`), this run edits it; otherwise it
creates one. A Feature that touches no screen skips steps 2 and 3.

```bash
repo="$(gh api 'repos/{owner}/{repo}' --jq .full_name)"
```

## 2 — Make the mockups

One per screen, each showing what the plan says that screen must show, in the product's own
terms and with its real copy where the plan has it. A mockup is a picture of a screen, not a
design system: enough layout, states and wording to be built and checked against.

**With the Penpot MCP connected,** build each screen in Penpot, one page or board per screen, and
export each as a PNG with `export_shape`. The Penpot link to the file is the editable source.
If more than one Penpot session is connected, ask the user which file to use rather than choosing.

**Without it,** write each screen as a self-contained SVG, with every colour, font and size
inline. Say that the mockups are SVG and not Penpot files, so that nobody expects an editable
source.

Keep the images in a scratch directory named for the Feature, one file per screen with a
lower-case hyphenated name.

**Without `AGTK_ASK_TOOL`, show them to the user before anything reaches GitHub.** Open each (the
PNG or SVG path, and the Penpot link when there is one), say what each shows, and wait for a yes. A
change request loops back here. Nothing is pushed and no issue is written until the user has seen
the pictures.

**With `AGTK_ASK_TOOL` set, showing and publishing swap,** because the user cannot open files in the
session. Push the images first (step 3), then ask through that tool, giving each screen's permalink,
what it shows and the Penpot link when there is one. In a private repository, the question also says
that the pictures open only for a signed-in viewer. A change request pushes a new commit and asks
again. No issue is written until the pictures are approved. The Feature's body holds the permalinks
of the approved commit; pictures that were not approved stay in the branch.

## 3 — Publish them

The images live on an unprotected orphan branch, `mockups`, which this skill pushes to directly:
no pull request, since a specification session has no business opening a change to the code's
history to record a picture. The Feature's body embeds each by a permalink pinned to a commit, so
the picture a person verified is the picture the body keeps showing. The directory keeps Features
from colliding:

- Without `AGTK_ASK_TOOL` it is `<feature number>-<slug>/`; the
  Feature has to exist first (step 4, created without screens) so that its number is known.
- With it set, it is `<slug>-<8 random hex digits>/`, since the pictures are pushed before a new
  Feature has a number. The digits come from `openssl rand -hex 4`, run once: a change request reuses the directory.

The commit subject carries the Feature's title, so it reaches git through a file and never the
command line: `MMD_<hex>` stands for a fresh delimiter generated in a Bash call of its own once the
title is final and matching no line of it, as the `issue-diagrams` skill's title rule says, and the
block below then runs as one Bash call. Its first two lines are its inputs. Write them out in full,
since shell variables do not survive between calls: the path of every picture, one quoted argument
each, and the directory without its closing slash.

```bash
(
set -- '<path of a picture>' '<path of the next picture>'
dir='<directory>'
[ $# -gt 0 ] || { echo "no picture is named" >&2; exit 1; }
tmp="$(mktemp -d)" && branch="mockups-$(openssl rand -hex 4)" || exit 1
trap 'git worktree remove --force "$tmp/tree"; git branch -qD "$branch" 2>/dev/null; rm -rf "$tmp"' EXIT
cat > "$tmp/msg" <<'MMD_<hex>' || exit 1
docs(mockups): <feature title>
MMD_<hex>
{
  # The temporary worktree stays empty: only its index is filled, so no ignore rule or filter applies.
  tip="$(git ls-remote origin refs/heads/mockups)" || exit 1
  if [ -n "$tip" ]; then
    git fetch origin refs/heads/mockups &&
      git worktree add --detach --no-checkout "$tmp/tree" FETCH_HEAD &&
      git -C "$tmp/tree" read-tree HEAD || exit 1
  else
    git worktree add --detach --no-checkout "$tmp/tree" HEAD &&
      git -C "$tmp/tree" symbolic-ref HEAD "refs/heads/$branch" || exit 1
  fi
  for f in "$@"; do
    blob="$(git hash-object -w --no-filters -- "$f")" &&
      git -C "$tmp/tree" update-index --add --cacheinfo "100644,$blob,$dir/${f##*/}" || exit 1
  done
  git -C "$tmp/tree" diff --cached --quiet || git -C "$tmp/tree" commit -q -F "$tmp/msg" || exit 1
  sha="$(git -C "$tmp/tree" rev-parse HEAD)" &&
    repo="$(git remote get-url --push origin | sed -E 's#/*$##; s#\.git$##; s#^.*[:/]([^:/]+/[^:/]+)$#\1#')" || exit 1
  for f in "$@"; do
    file="$dir/${f##*/}"
    [ "$(git rev-parse "${sha}:$file")" = "$(git hash-object --no-filters -- "$f")" ] ||
      { echo "the commit does not hold $f; two pictures may share a file name"; exit 1; }
    jq -rn --arg at "https://github.com/$repo/blob/$sha/" --arg file "$file" \
      '$at + ($file | split("/") | map(@uri) | join("/")) + "?raw=true"' >> "$tmp/links" || exit 1
  done
  git push origin "${sha}:refs/heads/mockups" || exit 1
} >&2
cat "$tmp/links"
)
```

The block prints one permalink per named picture, in the order they are named, and only after a push
that landed. It reads each back from the commit, which must hold that very picture, so a run that
printed nothing published nothing you may link to. A picture that has not changed gets a permalink
too. The block removes its temporary worktree and branch however it ends.

Never force-push, never delete the branch and never rewrite its history: a permalink is valid only
while its commit stays reachable from some ref. When the remote refuses the push because the branch
moved, run the block again. A push refused for any other reason, such as a protected branch, is a
**stop**: say so, and do not route the write through a pull request or any other branch.

Each printed line is the image URL of one screen, in this shape:

```
https://github.com/<owner>/<repo>/blob/<sha>/<dir>/<file>?raw=true
```

Copy it whole, wherever a permalink is asked for or embedded. Never put one together by hand: a
screen without a printed line has no permalink.

In a private repository those images render for signed-in viewers only. Say so when the repository
is private.

## 4 — Create or edit the Feature

The labels have to exist on the repository before an issue can carry them. Sync them first, as a
Bash call of its own, exactly as written, with nothing piped into or after it:

```bash
agtk backlog labels sync --repo "$repo"
```

It creates every canonical label that is missing and corrects one that differs; it deletes no
label and edits no issue, and when the labels already match it costs one read. On a non-zero exit,
report what it printed and go on.

The body opens with its **Summary** section: the Feature's goal, changes and risks, in two to
three minutes of reading, written for the Feature and not copied from the Initiative. Before the
body is posted or edited, invoke the `issue-diagrams` skill on it, which decides whether a diagram
earns its place and parse-checks any it keeps. Once it is posted, run that skill's section 4 render
check on the issue.

Write the body from the template to a file and pass it with `--body-file`; a body passed inline
with `--body` is rewritten by the shell before `gh` sees it. The body carries text drawn from the
Initiative and its request, which anyone who edited those issues could have written, so the heredoc
that writes it follows the `issue-diagrams` skill's fresh-delimiter rule: a delimiter generated in a
Bash call of its own once the body is final, matching no line of it, used for that one heredoc and
never a fixed word. The same holds each time the body is written back.

Every write to GitHub is one plain `gh` call in a Bash call of its own, with the body or title read
from a file. Never wrap it in a script: an interpreter that rewrites the body, a chain of several
writes, a loop over issues. The `gh issue edit`, `create` and `comment` grants match a command that
starts with that call, so a script around it matches none, and auto mode refuses it as an
unreviewed write even after the plan was approved. Change a body by editing its file with the file
tools, then write it; several issues are several calls. Where GraphQL is refused, the git
instruction's REST forms stand in for `gh issue`.

With `AGTK_ASK_TOOL` set, the body carries the approved permalinks from the start.

The title is what the product does after this Feature, written to a file under its own fresh
delimiter and never on the command line, as the `issue-diagrams` skill's title rule says;
`MMD_<hex>` stands for that delimiter, generated in a Bash call of its own once the title is final:

```bash
body="$(mktemp)"
# write the body into "$body", following the template
# without AGTK_ASK_TOOL, screens carry no images yet on a first pass
title="$(mktemp)"
cat > "$title" <<'MMD_<hex>'
<what the product does after this Feature>
MMD_<hex>
url="$(gh issue create --repo "$repo" --title "$(cat "$title")" \
  --body-file "$body" --label agtk:feature)"
feature="${url##*/}"
rm -f "$title"
```

Without it, once the mockups are published, put each permalink and the Penpot link into the
body and write it back:

```bash
gh issue edit "$feature" --repo "$repo" --body-file "$body"
rm -f "$body"
```

An existing Feature is edited with the same command, and its title changed only when its goal
changed. The title goes through a file under a fresh `MMD_<hex>` delimiter, generated in a Bash
call of its own once the title is final and matching no line of it, and the block below runs as
one Bash call, because shell variables do not survive between calls:

```bash
repo="$(gh api 'repos/{owner}/{repo}' --jq .full_name)"
feature=<the Feature's number>
title="$(mktemp)"
cat > "$title" <<'MMD_<hex>'
<what the product does after this Feature>
MMD_<hex>
gh issue edit "$feature" --repo "$repo" --title "$(cat "$title")"
rm -f "$title"
```

The Feature carries no state label.

## 5 — Link it, and create its stubs

Links take the numeric issue **id**, not the number:

```bash
id() { gh api "repos/$repo/issues/$1" --jq .id; }
```

`pages` below reads a GitHub list page by page to its end. Shell functions do not survive between
Bash calls, so define it in each one that uses it:

```bash
pages() { local p b; for p in $(seq 40); do b="$(gh api "${1}per_page=100&page=$p")" || return 1; jq -c '.[]' <<<"$b"; [ "$(jq length <<<"$b")" -eq 100 ] || return 0; done; return 1; }
```

**The Initiative.** The Feature is a sub-issue of it. Check first; a second link to the same parent
is refused:

```bash
pages "repos/$repo/issues/$initiative/sub_issues?" | jq .number | grep -qxF "$feature" \
  || gh api --method POST "repos/$repo/issues/$initiative/sub_issues" -F sub_issue_id="$(id "$feature")"
```

**The stubs.** For each item goal, in landing order, invoke `detail-backlog-item` to create a stub
(its shape B): the goal and a `Source:` line naming the branch the repository merges into, a
sub-issue of this Feature, blocked by the stub before it and labelled `agtk:backlog-item`,
`agtk:stub` and `agtk:blocked`. The first stub is blocked by the last item of the Feature this one
is ordered after, when the plan names one; otherwise it has no predecessor and carries
`agtk:backlog-item` and `agtk:stub` only.

A second run on the same Feature must not duplicate its stubs. Read its sub-issues first, and reuse
an item whose title matches a goal exactly:

```bash
pages "repos/$repo/issues/$feature/sub_issues?" | jq -r '[.number, .state, .title] | @tsv'
```

An item already carrying `agtk:queued`, `agtk:in-progress`, `agtk:built` or `agtk:in-review` is
somebody's work in progress: leave it as it is and say what the plan now says differently.

This skill never removes a link, never closes an issue and never deletes a label.

## 6 — Say what happens next

Output the Feature's URL and its `owner/repo#N`, then its stubs the same way, in landing order,
and the mockups' permalinks.

You never apply `agtk:queued`. The stubs cannot be queued: each holds a goal and nothing to
implement. Say that `/detail-feature owner/repo#<feature>` details every item of the Feature, and
that a person or the Factory queues the items after that.
