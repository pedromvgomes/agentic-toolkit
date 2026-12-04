# Planning the fixes

Read by `pr-review-resolver` at Phase 3, before writing the plan.

The plan should include:
- Each finding being addressed, with its number and title
- The specific files and locations that will be modified
- The concrete changes to be made (what code will be added, removed, or modified)
- How fixes that interact with each other (e.g., two comments about the same function) will be
  coordinated
- Any potential risks or side effects of the changes

This checkpoint exists because the cost of implementing the wrong fix is much higher than the cost
of reviewing a plan. The user knows the codebase context that you might not — let them catch issues
before code is written.
