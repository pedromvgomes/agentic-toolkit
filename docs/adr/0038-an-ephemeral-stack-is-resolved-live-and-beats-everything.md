# An ephemeral stack is resolved live, confirmed when it runs code, and beats everything

`agtk render --with <ref>` renders a **Stack** for that run only, from a local path or a
`URL[@ref]`, over the **Consumer**'s own stacks and content. It writes nothing to the **Entry
manifest** or the lockfile, so the next plain `agtk render` prunes what it rendered, through the
same stale-file pruning every render does. The default stack runs no render of its own, so the
stack lives until a render that does not name it: one a person runs, or a session-start render
hook a person set up themselves, which prunes it at the next session start, resume or compact.

**It is the one place `render` resolves a ref live.** Render otherwise reads only the committed
lockfile, so a render reproduces what was reviewed. An ephemeral stack cannot be in a lockfile
that describes what a colleague or CI renders, so a URL is resolved once for the run and its
resolved commit is printed. Two rules decide which refs resolve live:

- A `--with` URL is always live, even when the lockfile pins the same (URL, ref): a ref typed on
  the command line is a request for what it is now.
- Every other ref reached through a `--with` stack, in any file of its `extends:` closure, is
  lock-first and live on a miss: a pinned ref keeps its locked commit and an unpinned one is
  resolved for the run.

A ref the **Entry manifest** composes is never resolved live: its walk sees only the lockfile.
Resolving only the refs reachable solely through the ephemeral stack was the first rule written
down; it is amended on purpose, because a stack reached through a `--with` URL has refs of its
own that no lockfile can hold, and failing them would make a URL stack unable to extend anything.

Requiring a full SHA, or a local file only, was rejected: it makes "import it at that moment" a
lookup chore, which is the thing the feature removes. A single composite provider for the whole
render was rejected: an unpinned ref in the **Entry manifest** would resolve live and break the
lockfile guarantee. Ignoring the lock inside the ephemeral walk was rejected: a ref the entry
composes could render at a different commit than the entry's own.

**Content fetched live is confirmed when agtk would wire it to run.** What counts is what agtk
writes as executable, not the category it arrives in: a hook, an MCP server, a settings fragment,
and any definition carrying a `hooks:` key (ADR 0033 keeps a skill's foreign keys, so a
skills-only stack can run a script). Text that merely tells the model to run something is not
detected. The
render lists them with the resolved commit across the stack's whole `extends:` closure and asks,
or takes `--yes`; without a terminal and without `--yes` it fails before writing anything. A local
path is a file the person named, so its own executable content is listed and not confirmed; the
URLs it extends are live content like any other.

**An ephemeral stack beats the **Consumer**'s own content.** It is an explicit instruction given
for this run, and a definition that loses to a local file of the same name would make the import
silently do nothing. The cost is a precedence level above local content, which exists only for the
duration of a flagged render. Every collision it wins is reported. With several `--with`, a later
one beats an earlier one.

**It renders in project scope only.** In user scope its hooks and MCP servers would sit in
`~/.claude` with nothing to remove them, the longest lifetime for the riskiest content.

`--stack` is not this feature: it replaces the **Entry manifest** with a stack from a toolkit
checkout, so it cannot add to the repository's own stacks or take one from outside the catalog.
`--with` refuses to combine with it.
