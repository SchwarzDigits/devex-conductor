---
name: dxc-commit-message
description: Generate a Conventional Commit message from worktree changes and the approved plan without Markdown formatting.
---

# Commit Message Generation

1. Derive the summary by reading the plan in `docs/plans/` and inspecting relevant workspace files in read-only mode without narrating intermediate steps. Do not run shell commands or git commands.
2. Return ONLY the plain-text commit message formatted strictly according to these rules:
   1. Use the Conventional Commits specification (`feat:`, `fix:`, `refactor:`, `chore:`, `docs:`, `test:`).
   2. Write in American English and present tense.
   3. Do not use Markdown formatting.
   4. Keep the subject on one line and within 72 characters.
   5. Wrap the body at 72 characters. Break only at word boundaries, and only when the next word would exceed 72; a line that fits stays one line. Use one blank line between the subject and the body and between paragraphs.
