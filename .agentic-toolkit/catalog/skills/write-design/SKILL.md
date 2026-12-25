---
name: write-design
description: |
  Create or update a repository's `DESIGN.md`, its visual design system in the open DESIGN.md format: design tokens (colours,
  type, spacing, corner radius, motion, components) with the prose that says how to apply them. Reads the interface code for the
  values in use and asks the user which are principles. For repositories with a user interface. Trigger on "write a DESIGN.md",
  "document the design system", "update DESIGN.md", "extract our design tokens".
requires:
  - skills/settle-decisions
---

# Write the design document

`DESIGN.md` sits in the root and describes how the product looks and sounds, in Google's
[DESIGN.md format](https://www.npmjs.com/package/@google/design.md). It is not software design: that is
`docs/ARCHITECTURE.md`. A repository with no user interface needs none, so say so and stop.

## 1 — One owner

When the `impeccable` skill is available, it owns the file: run its `document` command to create or
refresh `DESIGN.md`, then go to step 3 for what it could not decide. Two writers with different ideas of
the file undo each other.

`hallmark` treats a design file in the root as locked and follows it. It does not compete.

## 2 — Read the interface

Read `DESIGN.md` if it exists, then the theme or token files, the global styles, the shared components
and a few real screens. Collect the values in use and how often each appears. Many near-identical values
are drift, not a palette.

For an update, read what the change touches and edit only the tokens and sentences it affects.

## 3 — Settle the principles

Code shows habits. The user says which are principles. Take these to `settle-decisions`:

- which of several near-identical values is the token
- what each colour and type level is for
- the personality in two or three adjectives, and what they rule out
- the Do's and Don'ts, since each becomes a rule that reviews enforce

When a question cannot be put to anybody, leave the point out and list it in your report.

## 4 — Write it

Tokens go in YAML front matter and are the binding values. Prose goes in `##` sections, in this order,
leaving out any that do not apply:

1. Overview
2. Colors
3. Typography
4. Layout
5. Elevation & Depth
6. Shapes
7. Motion & Micro-interaction
8. Voice & Content Strategy
9. Components
10. Do's and Don'ts

```yaml
---
version: alpha
name: <product>
colors:
  primary: "#1A1C1E"
typography:
  body-md:
    fontFamily: Public Sans
    fontSize: 16px
    fontWeight: 400
    lineHeight: 1.6
spacing:
  md: 16px
rounded:
  sm: 4px
components:
  button-primary:
    backgroundColor: "{colors.primary}"
    rounded: "{rounded.sm}"
---
```

`primary` is required once `colors` is present. A component refers to a token as `{group.name}` rather
than repeating its value. List a token group you leave out on purpose under `omitted:` with the reason.
The full format is printed by the linter's `spec` command.

## 5 — Check and report

Run the format's own linter, at exactly this version. It is a package run with the session's access, so
ask the user before running any other version of it, a newer one included:

```bash
npx --yes @google/design.md@0.5.0 lint DESIGN.md
```

Fix every error, and a contrast warning too unless the user accepts it. When the linter cannot be
installed, say the file is unchecked. Report what was written, what the user settled and what was left
out.
