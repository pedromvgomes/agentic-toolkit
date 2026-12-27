# A render reads only the local files git tracks

A branch writes the entry manifest and can commit links, so it decides which files of a checkout are
read as definitions and rendered into `CLAUDE.md` and `AGENTS.md`. The link guard keeps those reads
inside the project, which does not help with what the person keeps there and never commits, a `.env`
for one.

## Decision

In a git repository, `agtk` reads a local definition, context file, stack or bundle companion only
when git tracks it: `git ls-files --cached`, so a staged file counts. A file marked `skip-worktree` or
`assume-unchanged` is refused, since that is how private values are kept in a committed file. The rule
sits in the link guard and judges the canonical name a read resolves to, so a link's target is held to
it as a file named directly is. Every command that resolves applies it, and a `--source` or `--with`
tree is judged by the repository that holds it. A project in no repository has no rule.

The entry manifest and the lockfile are not covered, so `agtk init && agtk lock` works before
anything is staged. Nor is the memory store.

git runs in the directory that holds `.git`, without the `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`
and `GIT_INDEX_FILE` a hook exports. Below that directory a branch can commit what git takes for a
repository of its own, with a config that names commands and an index that vouches for any file. A
repository git cannot list fails the command.

## Considered options

- **Refuse what git ignores.** The branch whose render is the problem also writes `.gitignore`: it
  drops the line that ignores `.env` and the check passes.
- **Warn and render.** The content is in the instructions file by the time the warning is read, a
  session start or a script reads no warning, and a repository that commits rendered output publishes
  it.
- **Count the files of a submodule.** `.gitmodules` maps a submodule to a directory and a branch writes
  it, so a branch can have the index of a submodule already checked out answer for the person's own
  directory.
- **Refuse uncommitted edits too.** It would keep a definition being written from rendering until each
  edit is staged. The edits of a tracked file stay readable, which the threat model lists as a gap.
- **Accept the risk.** Rendering a branch to look at it is ordinary, and nothing about it says that a
  secret moves into every agent's context.

## Consequences

- A new local definition, context file or stack has to be `git add`ed before it renders, and so does a
  companion file in a skill or agent bundle. An untracked file a bundle holds by accident fails the
  render rather than being copied.
- Definitions kept in a submodule do not render from the project around it; `--source` on the submodule
  or a remote stack does.
- `agtk` needs a working `git` in any directory that lies in a repository.
- A project without a `.git` of its own that sits inside a repository, such as a home directory under
  version control, is judged by that repository.
- Names match exactly, so a path written in another letter case or Unicode form is refused on a
  filesystem that would open it.
