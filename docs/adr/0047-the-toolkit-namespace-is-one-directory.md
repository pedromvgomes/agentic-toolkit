# The toolkit namespace is one directory

Superseded by `docs/adr/0049-a-repo-keeps-its-agentic-content-in-one-namespace.md`.

The configuration `agtk` reads about itself in a **Consumer** was named by a prefix: the file
`.agentic-toolkit.yaml` and its lockfile `.agentic-toolkit.lock.yaml` at the root, beside the
directory `.agentic-toolkit/` that holds the configuration of one part of `agtk`. Three root
paths claimed one name, and the glossary had to explain that the file was a sibling of the
directory rather than something missing from it.

## Decision

**Everything is in `.agentic-toolkit/`.** The **Entry manifest** is `.agentic-toolkit/manifest.yaml`
and its lockfile `.agentic-toolkit/lock.yaml`. Subdirectories keep their role: each holds the
configuration of one part of `agtk`, at a path that part fixes, read at a git ref.

**The project root is the directory that holds `.agentic-toolkit/`.** Every path the Entry
manifest names — `root:`, `context:`, `memory.root`, a local **Stack** ref, the **Catalog** — is
relative to it, as the schema has always described them. Moving the manifest without this would
move each of those defaults into `.agentic-toolkit/`, since a path may not climb out with `..`. A
manifest `--config` names outside any `.agentic-toolkit/` directory roots its paths at its own
directory, as every manifest did before, and its lockfile is written beside it.

**The old layout is refused, not read.** A command run in a working tree that holds
`.agentic-toolkit.yaml` or `.agentic-toolkit.lock.yaml` stops with the `git mv` that moves it, and
one that holds both layouts stops too. A read at a git ref accepts the old names, so the commit that
makes the move is not taken for an unmanaged repo. This is how the review manifest's and the memory
store's moves out of `.agents/` were made.

## Considered options

- **Keep the root file and the directory side by side.** Three claimed paths for one tool, and a
  rule a reader has to be told. Rejected.
- **`.agentic-toolkit/config.yaml`.** Collides with the user-level `config.yaml` that `agtk config`
  manages, which is a different file with a different owner. Rejected for `manifest.yaml`, the
  glossary's own term and the review manifest's file name.
- **Root paths at the manifest's directory, as before.** Would make the defaults
  `.agentic-toolkit/agentic/` and `.agentic-toolkit/.memory/`, putting committed content inside the
  namespace. Rejected.
- **Fall back to the old names, or move them automatically.** A fallback keeps two layouts alive
  and hides the move; a command that rewrites a repo's tracked files on its own is a surprise in a
  diff nobody asked for. Rejected for a refusal that names the command.
