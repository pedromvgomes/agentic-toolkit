---
paths:
  - "**/*.tsx"
  - "**/*.jsx"
  - "**/*.vue"
  - "**/*.svelte"
  - "**/*.astro"
  - "**/*.html"
  - "**/*.css"
  - "**/*.scss"
  - "**/*.sass"
  - "**/*.less"
  - "**/*.swift"
  - "**/*.kt"
  - "**/*.dart"
  - "DESIGN.md"
---
Applies when the change touches something a user sees and the "Base documents" folder named under "The code" below holds `DESIGN.md`. Otherwise skip this note and do not report the absence.

Read that copy before you judge the interface. Its tokens (colours, type, spacing, corner radius, motion, components) are the binding values, and its prose says how they are applied:

- A literal value where a token exists for that purpose is a finding: name the token.
- A change that breaks a stated rule, a "Don't" above all, is a finding: cite it.
- When the change also edits `DESIGN.md`, file one finding on the edit, naming each token or rule it changes, removes or loosens, for the owner to confirm. Code that only follows an edited value is not a second finding.
- Taste is not a finding. Where the document says nothing, file nothing on this ground.
