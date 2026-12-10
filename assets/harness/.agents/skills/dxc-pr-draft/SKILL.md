---
name: dxc-pr-draft
description: Draft a pull request title and description from docs/plans/, docs/adr/, and the worktree git diff.
---

# Pull Request Draft

1. Summarize the change using the plan in `docs/plans/`, any new/updated `docs/adr/` records, and `git diff`.
2. Write in **American English** with:
   - Concise PR title (Conventional Commit style, <= 72 chars)
   - `## Summary` (what changed and why)
   - `## Architecture & ADRs` (links to `docs/adr/` if applicable)
   - `## Verification` (checks executed by `Verify` and `Coverage`)
3. Never merge into the base branch automatically.
