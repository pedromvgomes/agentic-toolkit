---
name: write-architecture
description: |
  Create or update a repository's `docs/ARCHITECTURE.md`, the short map agents read before changing a module boundary: what the
  system does, where things live, which invariants hold and what cuts across modules. Reads the source for the map and asks the
  user whether each invariant it spots is meant. Trigger on "write an ARCHITECTURE.md", "document the architecture", "update the
  architecture doc", "map this codebase", "write down this invariant".
requires:
  - skills/settle-decisions
---

# Write the architecture document

`docs/ARCHITECTURE.md` answers two questions for somebody new to the code: where is the thing that does
X, and what must stay true when I change it. It is a map of a country, not an atlas of its states: how a
module works inside belongs beside that module.

## 1 — Read what exists

Read `docs/ARCHITECTURE.md`, an `ARCHITECTURE.md` in the root, the README, `CONTEXT.md`, the ADRs, and
the project-structure part of `AGENTS.md` or `CLAUDE.md`. Link to what is already written; two copies
drift. An architecture document found in the root is updated where it stands only when the user keeps it
there: reviews read `docs/ARCHITECTURE.md`, so propose moving it.

For an update, read the modules the change touches and edit only the statements they affect.

## 2 — Read the source

Start from the entry points and follow one real request or command to its end. Then list:

- the coarse modules, what each is for, and which may depend on which
- the few types and files a reader has to know by name
- where the system meets the outside: network, disk, other services, processes it starts
- what cuts across modules: errors, configuration, logging, testing, code generation
- candidate invariants: a dependency that is consistently absent, a layer everything goes through, a
  rule a test or a linter enforces

## 3 — Settle the invariants

An invariant in this document is a rule that reviews enforce, and code shows only what is, not what is
meant.

- One a test, a linter, an ADR or a written rule already enforces is settled: cite that.
- Any other goes to the user through `settle-decisions`: is this absence deliberate, or has it just not
  happened yet? State what the rule would forbid.

When a question cannot be put to anybody, leave the candidate out and list it in your report.

## 4 — Write it

One or two pages, with these sections, dropping any that would be empty:

1. **Overview**: the problem it solves and the shape of the solution, in a few sentences.
2. **Code map**: one entry per coarse module, giving its path, its purpose and what it may depend on.
   Name important files and types without line numbers.
3. **Invariants**: each on its own line as `**Invariant:** <a sentence that can be broken>`, with the
   test or ADR that holds it, if any. Say what is deliberately absent, which nobody can see by reading.
4. **Boundaries**: where it meets the outside, and what is on each side. Trust belongs in
   `docs/THREAT_MODEL.md`: link to it.
5. **Cross-cutting concerns**.
6. **What this is not**: the nearby things it deliberately does not do.

Leave out what changes often: counts, versions, lists of every file. Draw a diagram only where the
shape is a flow or a layering that prose flattens, as a fenced `mermaid` block.

## 5 — Check and report

Open every path the document names and confirm the sentence beside it. Report what was written, which
invariants the user settled, and the candidates left out.
