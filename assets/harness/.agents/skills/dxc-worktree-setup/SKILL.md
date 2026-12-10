---
name: dxc-worktree-setup
description: Create and verify an isolated git worktree side-by-side with the main repository using the <REPO>--<BRANCH> naming convention before planning or implementation.
---

# Worktree Setup

## Rules

1. **Always use the `git` CLI explicitly** (`git worktree add ...`). Never create worktrees with ad-hoc directory copies or non-git tools.
2. **Side-by-side placement:** Place the worktree next to the main repository directory using `<REPO>--<BRANCH>`.
3. **No slashes in directory name:** Replace any `/` in `<BRANCH>` with `-` (for example, `feat/auth-flow` in `myrepo` becomes `../myrepo--feat-auth-flow`).
4. **Never merge back automatically:** Leave the worktree isolated on its branch when work completes.

## Procedure

1. Determine the repository root and name:
   ```bash
   REPO_ROOT="$(git rev-parse --show-toplevel)"
   REPO_NAME="$(basename "$REPO_ROOT")"
   ```
2. Normalize the branch name for the directory suffix (replace `/` with `-`):
   ```bash
   BRANCH="feat/my-feature"
   DIR_SUFFIX="${BRANCH//\//-}"
   WORKTREE_DIR="$(dirname "$REPO_ROOT")/${REPO_NAME}--${DIR_SUFFIX}"
   ```
3. Create the worktree via the `git` CLI:
   ```bash
   git worktree add -b "$BRANCH" "$WORKTREE_DIR"
   ```
   If the branch already exists:
   ```bash
   git worktree add "$WORKTREE_DIR" "$BRANCH"
   ```
4. Change into `$WORKTREE_DIR` before creating `docs/plans/` or `docs/adr/` files.
