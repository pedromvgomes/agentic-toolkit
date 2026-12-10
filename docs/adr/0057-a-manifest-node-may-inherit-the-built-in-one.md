# A manifest node may inherit the built-in one

Amends `docs/adr/0045-review-notes-replace-convention-docs.md` and the consumer guide for what
"a manifest is used whole" means.

A repo that writes a **Review manifest** replaces the built-in whole. A repo that only wants to
add a node, such as a critical surface, would then own the reviewer roster and keep it current
by hand, and a repo with no manifest cannot add the node at all.

## Decision

**Each top-level node is either the repo's or the built-in manifest's, never a mix.** A node a
repo declares is used whole. A node it omits is as it is today: absent, which is an error for
the nodes that are required (`reviewers`, `panels`, `defaults`) and none for the rest, so no
existing manifest changes meaning and the manifest `version` stays 1. A node it sets to the
string `inherit` is the built-in manifest's node, whole. `inherit` stands alone as the node's
value: there is no "inherit and add my rules", so a repo that adjusts a node writes the whole
node. `version` is not inheritable.

**An inherited node is resolved when the manifest is parsed,** into the same value a declared
node produces, so what reads the node's value does not branch on where it came from. Which
nodes were inherited is carried beside the manifest, for the two things that need it: the
leniency below and the labels in the output. Each node's decoder is one generic type that
accepts the node's normal shape or the string `inherit`, so a new node is inheritable by being
declared with it. The built-in manifest itself never says `inherit`.

**Provenance is per node.** The `escalate` node's leniency toward a rule that cannot be
evaluated is a property of that node: such a rule is skipped when the node is the built-in's
and refused when the repo wrote it, because the leniency exists for rules the repo did not write
and cannot narrow. A repo that sets `escalate: inherit` keeps it. No other node has a rule to
be lenient about. The output lists the inherited nodes beside its existing manifest label, and
`explain` labels each node as the built-in's or the repo's.

`exclude: inherit` adds nothing to the mechanical exclusions, which are code and always apply.
`critical: inherit` is the built-in's node, which is empty.

A repo that overrides one node and inherits another that names it, in either direction, gets a
reference to something that does not exist, and validation reports it, naming the inherited
node. `judge: inherit` and an omitted `judge` differ, as the built-in's judge and none; a panel
that needs a validator the manifest does not declare is reported the same way. The author fixes
it; the rule does not guard against it.

## Consequences

An inherited node is the running binary's, not the base ref's: a repo that inherits `panels`
depends on the built-in panel names, and a release that renames one breaks its manifest at
parse time. An older agtk reading a manifest that says `inherit`, or that declares a node it
does not know, fails with a strict-decode error and not a version refusal. The release notes say
both.

`code-review init` still writes a copy of the whole built-in manifest.

## Considered and rejected

**Omission inherits.** It makes a repo with no `escalate:` start escalating to `secured` after
an upgrade, with no change to its manifest. Making that safe needs a manifest version that old
manifests are refused at, or a bare empty node that YAML reads as null for "none", which an
author cannot tell from a forgotten value.

**A manifest `extends: builtin`.** It is all-or-nothing, so it cannot say "the built-in roster
and my own escalation rules".

**A separate file for the critical surface.** It would be a second place to look for what a
review does, to solve a problem every future node has too.

**One provenance flag per manifest.** A repo that inherits `escalate` would be refused for a
built-in rule it cannot edit without copying the whole node.
