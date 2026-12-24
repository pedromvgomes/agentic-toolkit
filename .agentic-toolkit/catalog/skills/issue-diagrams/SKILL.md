---
name: issue-diagrams
description: |
  Decide whether an Initiative, Feature or backlog item earns a diagram, write it as a fenced `mermaid` block, parse-check it
  with pinned `mermaid` and `jsdom` before it is posted, and confirm the render on GitHub afterwards when a browser tool is
  available. A diagram that fails is fixed or dropped, never posted broken or unchecked. Read by whatever writes an issue's
  body. Trigger on "add a diagram to the issue", "draw the flow", "diagram this state machine", "mermaid".
requires:
  - instructions/caller-named-tools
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

A ```` ```mermaid ```` block inside a longer fence that quotes other text, such as an Initiative's
`## Request` section, is quoted material, not a diagram of the body: it is never extracted, copied
into the body or parse-checked. Only a block standing in the body itself is a diagram.

## 3 — Parse-check before posting

Every diagram is parsed before the body carrying it is posted or edited. The check is a syntax-only
parse with `mermaid` in `jsdom`, installed into one temporary directory a session creates once and
reuses for every diagram it checks. Every package in it, the dependencies of those two included, is
pinned: a resolution cut off at a fixed date must hash to the value below before anything installs.

**Once per session.** When this session already has the directory and `$dir/pinned` exists in it,
reuse it. A directory without `pinned` is never reused: `node_modules/mermaid` in it proves nothing
about what was installed. Otherwise create it, remember the path it prints and use that literal path in every
later command — shell variables do not survive between calls:

```bash
dir="$(mktemp -d)" && echo "$dir"
```

Every file in `$dir` is written through Bash, with a heredoc whose `cat >` line names that literal
path. The commands that invoke this skill grant no `Write` tool outside their domain documents, so
a `Write` call to `$dir` is refused. The delimiter is quoted (`<<'EOF'`), so the shell expands
nothing before the closing delimiter and the file arrives byte for byte.

A heredoc ends at the first line equal to its delimiter, and every line after that one runs as
shell in a call that holds `GH_TOKEN` and `gh`'s login. The fixed `EOF` is therefore used only for
`package.json`, `pin.mjs` and `check.mjs`, whose every line this skill spells out. Any other text —
a diagram above all, which can carry an issue's text written by anyone — is written under a
**fresh delimiter**:

1. Finish the text. Then, in a Bash call of its own, generate a delimiter for that one heredoc:

   ```bash
   printf 'MMD_%s\n' "$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
   ```

   It prints `MMD_` and 24 hex digits; that whole line, written below as `MMD_<hex>`, is the
   delimiter.
2. Check that no line of the text equals it; if one does, generate another.
3. Write the file with it, literally, as the quoted delimiter `<<'MMD_<hex>'` and as the closing
   line.

Never reuse a delimiter, never generate one before the text is final, and never use a fixed word.

An issue or pull request title is never written on a command line, in double or single quotes:
`$(...)`, backticks and `$VAR` expand inside double quotes, and a `'` in the title ends single
ones. Write it to a temporary file under its own fresh delimiter generated for that title, by the
same steps as a body, and pass it as `--title "$(cat "$title")"`; the result of a command
substitution inside double quotes is never parsed again.

```bash
title="$(mktemp)"
cat > "$title" <<'MMD_<hex>'
<the one-line title>
MMD_<hex>
```

Write `$dir/package.json`:

```bash
cat > "$dir/package.json" <<'EOF'
{"private":true,"type":"module","dependencies":{"jsdom":"31.2.0","mermaid":"12.4.1"}}
EOF
```

And `$dir/pin.mjs`. It reads only the lockfile and imports nothing outside node itself:

```bash
cat > "$dir/pin.mjs" <<'EOF'
import { readFileSync } from "node:fs";
import { createHash } from "node:crypto";

const want = "710be3a194cbc58c14ee6e0bf2932033055b34e6cfef226e34a4b398148090f3";
const lock = JSON.parse(readFileSync(process.argv[2], "utf8"));
const lines = new Set();
for (const [path, pkg] of Object.entries(lock.packages)) {
  if (path) lines.add(`${path.replace(/^.*node_modules\//, "")}@${pkg.version} ${pkg.integrity}\n`);
}
const got = createHash("sha256").update([...lines].sort().join("")).digest("hex");
console.log(got === want ? "pinned" : `mismatch ${got}`);
process.exit(got === want ? 0 : 1);
EOF
```

Then resolve, check the pin, install and mark the directory, as one chain so that `npm ci` cannot
run after a failure and `pinned` exists only when every step succeeded:

```bash
(cd "$dir" \
  && npm install --package-lock-only --ignore-scripts --no-audit --no-fund --before=2026-12-11T03:00:00Z \
       --legacy-peer-deps=false --strict-peer-deps=false \
  && node pin.mjs package-lock.json \
  && npm ci --no-audit --no-fund --ignore-scripts \
  && touch pinned)
```

npm runs from inside `$dir`, never with `--prefix`: run from another project's directory,
`--prefix` makes npm record that project as a link in the lockfile, and `npm ci` then refuses it.

Resolving downloads no package code. The hash covers every package's version and integrity, and
`npm ci` refuses a tarball whose integrity differs, so no dependency floats. `mismatch`, or any
other failure in the chain, means the check cannot run and the directory is not reused: drop the
diagram, then delete the directory with `rm -rf "$dir"`.

A registry mirror has to serve publish times for `--before` to hold; a mismatch on a mirror that does not
drops the diagram like any other mismatch.

Then write `$dir/check.mjs`. It stays in `$dir` so `node` resolves both packages from
`$dir/node_modules`:

```bash
cat > "$dir/check.mjs" <<'EOF'
import { readFileSync } from "node:fs";
import { JSDOM } from "jsdom";

const { window } = new JSDOM("");
globalThis.window = window;
globalThis.document = window.document;
const { default: mermaid } = await import("mermaid");

const text = readFileSync(process.argv[2], "utf8");
try {
  await mermaid.parse(text);
  console.log("ok");
} catch (err) {
  const message = String(err?.message ?? err);
  const last = text.trimEnd().split("\n").length;
  const first = err?.hash?.loc?.first_line;
  const line = first ? Math.min(first, last) : "?";
  console.log(`error at line ${line}\n${message}`);
  process.exit(1);
}
EOF
```

**Each diagram.** Write the block's contents, without the fences, to `$dir/diagram.mmd` under a
fresh delimiter generated for this diagram, standing literally in both `MMD_<hex>` places, and the
diagram's lines where the placeholder is:

```bash
cat > "$dir/diagram.mmd" <<'MMD_<hex>'
<the diagram, without its fences>
MMD_<hex>
```

Then run the check with an empty environment, because the parse executes third-party
code. That withholds credentials held in environment variables (`GH_TOKEN`, `GITHUB_TOKEN` and
similar); files the user can read, including `gh`'s stored login, stay readable to the process. The
pin (the embedded hash plus `npm ci` integrity) is what keeps hostile code out, and the empty
environment is defence in depth:

```bash
env -i PATH="$PATH" node "$dir/check.mjs" "$dir/diagram.mmd"
```

- `ok`, exit 0 — the diagram parses; it may be posted.
- `error at line N`, exit 1, then mermaid's message — fix the diagram and run it again. `N` counts
  from the diagram's first line, and the mistake is on it or the line before it; an unclosed
  bracket is reported on the line that opened it. The line number inside mermaid's own
  message counts differently and can exceed the diagram's length; go by `N`. `line ?` means mermaid
  named no line, as when the first line names no diagram type it knows, or when the diagram type's
  parser reports none. `N` is approximate when the diagram carries frontmatter or `%%` comment
  lines, which mermaid strips before it parses.

**When the check cannot run** — `node` or `npm` missing, the install failing for want of a network,
`pin.mjs` printing `mismatch` or any other step of the install chain failing, `node` too old for `jsdom` 31.2.0 (it needs `^22.22.2`, `^24.15.0` or
`>=26`), or the script failing any other way than the two outcomes above — drop the diagram from the
body and tell the user which diagram was dropped and why. Never post a diagram unchecked.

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
