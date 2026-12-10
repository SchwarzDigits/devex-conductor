---
name: dxc-plan-authoring
description: Structure and checklist format for implementation plans written by dxc/spec to docs/plans/YYYY-MM-DD-<slug>.md.
---

# Plan Authoring

## Location & Naming

- Save plans to `docs/plans/YYYY-MM-DD-<slug>.md` inside the active `<REPO>--<BRANCH>` worktree.
- Write all content in American English.

## Required Sections

1. **Objective & Scope:** State what is being built and explicit non-goals.
2. **Target Files & Components:** List files/modules to create or modify.
3. **Implementation Steps (`- [ ]` Checkboxes):** Break work into concrete, verifiable code/config/build steps using Markdown checkboxes (`- [ ]`). Do NOT include test or lint execution commands (`go test`, `go vet`, `npm test`, `pytest`) as implementation checkboxes; `Implement` is forbidden from running test suites.
4. **Verification Criteria:** Define what `Review`, `Verify`, and `Coverage` must check (commands, edge cases, invariants).
