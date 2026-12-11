---
name: issue-diagrams
description: |
  Decide whether an Initiative, Feature or backlog item earns a diagram, write it as a fenced `mermaid` block, parse-check it
  with pinned `mermaid` and `jsdom` before it is posted, and confirm the render on GitHub afterwards when a browser tool is
  available. A diagram that fails is fixed or dropped, never posted broken or unchecked. Read by whatever writes an issue's
  body. Trigger on "add a diagram to the issue", "draw the flow", "diagram this state machine", "mermaid".
---

# Issue diagrams

A diagram in an **Initiative**, **Feature** or **Backlog item** (terms in `CONTEXT.md`) is part of
its body, read by people on GitHub. This skill owns when one is drawn, its form, and the two checks
it passes: a parse before posting and a look at the render after.

## 1 — Whether a diagram earns its place

Draw one when the issue's content has a shape prose flattens:

- **a flow** — a request moving through steps or components, with branches;
- **a state machine** — states and the transitions between them, and what triggers each;
- **an ordering** — Features or items that land in sequence, or depend on one another.

Draw none when the content carries none of those: a list of fields, one self-contained change, a
rule stated in a sentence. A diagram that restates a list as boxes adds nothing and is one more
thing to keep true. One diagram per shape; keep it to what the issue says, with no node the body
does not explain.

## 2 — Its form

A fenced block with the `mermaid` info string, in the issue body, which GitHub renders in place:

````markdown
```mermaid
flowchart TD
  A[Queued] --> B{Verified?}
  B -->|yes| C[In progress]
  B -->|no| D[Refused]
```
````

Never an image: an exported picture cannot be edited in the issue, drifts from the text beside it,
and a reader cannot see what it was drawn from.

## 3 — Parse-check before posting

Every diagram is parsed before the body carrying it is posted or edited. The check is a syntax-only
parse with `mermaid` in `jsdom`, installed at exact versions into one temporary directory a session
creates once and reuses for every diagram it checks.

**Once per session.** When this session already has the directory, with `node_modules/mermaid` in
it, reuse it. Otherwise create it, remember the path it prints and use that literal path in every
later command — shell variables do not survive between calls:

```bash
dir="$(mktemp -d)" && echo "$dir"
npm install --prefix "$dir" --no-save --no-audit --no-fund --ignore-scripts mermaid@12.4.1 jsdom@31.2.0
```

Then write this script to `$dir/check.mjs`. It stays in `$dir` so `node` resolves both packages
from `$dir/node_modules`:

```js
import { readFileSync } from "node:fs";
import { JSDOM } from "jsdom";

const { window } = new JSDOM("");
globalThis.window = window;
globalThis.document = window.document;
const { default: mermaid } = await import("mermaid");

try {
  await mermaid.parse(readFileSync(process.argv[2], "utf8"));
  console.log("ok");
} catch (err) {
  const message = String(err?.message ?? err);
  const line = /on line (\d+)/.exec(message)?.[1] ?? (err?.hash ? err.hash.line + 1 : "?");
  console.log(`error at line ${line}\n${message}`);
  process.exit(1);
}
```

**Each diagram.** Write the block's contents, without the fences, to a file in `$dir` and run:

```bash
node "$dir/check.mjs" "$dir/diagram.mmd"
```

- `ok`, exit 0 — the diagram parses; it may be posted.
- `error at line N`, exit 1, then mermaid's message — fix the diagram and run it again. `N` counts
  from the diagram's first line, and the mistake is on it or just before it (an unclosed bracket is
  reported where the parser gave up). `line ?` means mermaid named no line, as when the first line
  names no diagram type it knows.

**When the check cannot run** — `node` or `npm` missing, the install failing for want of a network,
`node` too old for `jsdom` 31.2.0 (it needs `^22.22.2`, `^24.15.0` or `>=26`), or the script failing
any other way than the two outcomes above — drop the diagram from the body and tell the user which
diagram was dropped and why. Never post a diagram unchecked.

This parse is no proof that GitHub renders it. GitHub renders with its own `mermaid` version, which
is not 12.4.1, and the parse lays nothing out; a diagram can pass here and still fail there. Section
4 is the only check of the render.

## 4 — Confirm the render after posting

When a browser tool is available, open the issue it was posted to and look at each diagram. A
rendered diagram shows as a drawing; a failed one shows GitHub's error box with mermaid's message in
place of the drawing. A private repository the browser is not signed in to shows nothing to judge,
which counts as no browser.

When no browser tool is available — the default stack ships none, so this is the usual outcome —
tell the user **render unconfirmed**, naming the issue and its diagrams. Do not report a diagram as
rendered on the strength of the parse.

## 5 — A diagram that fails

A diagram that fails either check is fixed or dropped, never left broken in an issue. Fix it, parse
it again and edit the body with the fixed block; or remove the block and say so. After an edit that
fixes a failed render, look at the render again under section 4.
