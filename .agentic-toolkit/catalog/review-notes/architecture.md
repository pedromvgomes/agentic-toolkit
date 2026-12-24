Applies when the "Base documents" folder named under "The code" below holds `docs/ARCHITECTURE.md`. When there is no such folder, or it lacks the file, skip this note and do not report the absence.

Read that copy before you judge where the change puts code and what it makes depend on what:

- A change that breaks an invariant it states is a finding: cite the invariant and the line that breaks it. When the change also rewrites that invariant to match, the finding is the rewrite, for the owner to confirm.
- A change that makes one of its statements untrue and leaves the document as it was is a finding, one for the document however many statements it affects.
- The document is a map, not an inventory: code it does not mention is not a finding.
