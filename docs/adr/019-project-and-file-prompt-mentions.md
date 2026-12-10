# ADR 019: Workspace Project (#) and Repository File (@) Prompt Mentions

## Status

Accepted (2026-12-07)

## Context

When authoring task requirements in the "New Pipeline Run" dialog or refining plans in the Interactive Specify chat input, developers frequently need to reference files inside the active project/worktree as well as sibling repositories in the central workspace (ADR 001).

However, `dxc` orchestrates multiple heterogeneous AI harnesses (`opencode`, `claude`, `codex`, `pi`, `fsd`) via standard input pipes (ADR 001, ADR 010), and non-OpenCode harnesses do not natively interpret `#project` or `@file` UI tokens. Furthermore, an agent running inside `<work_dir>` (for example `/workspace/repo-a--feat-x`) cannot resolve a bare `#repo-b` label without knowing the concrete relative path to `/workspace/repo-b`.

## Rules & Solutions

- **Keep `#project` and `@file` Tokens in UI and Dialog History ->** The web UI inserts `#<project-id> ` for sibling workspace projects and `@<rel-path> ` for files inside the active project/worktree. Stored chat transcript events (`"User: ..."`) and UI inputs preserve these `#` and `@` tokens verbatim so dialog history remains readable.
- **Harness-Side Relative Path Resolution in Specify Turns ->** Before dispatching a user prompt to the Specify harness (`runSpecTurn`), the server transforms valid mentions into concrete relative paths rooted at `run.WorkDir` (falling back to `run.RepoDir`):
  - `#<project-id>` (matching a workspace project other than the run's own repository) is replaced with `filepath.ToSlash(filepath.Rel(baseDir, projectPath))` (e.g., `../other-project`).
  - `@<rel-path>` is replaced with `<rel-path>` only when `<rel-path>` resolves strictly within `baseDir` (rejecting absolute paths and `..` traversal) and points to an existing non-directory file on disk. Unmatched tokens (such as email addresses, Markdown headings `##`, or code annotations like `@Override`) remain untouched.
- **Project-Scoped Autocomplete Boundaries ->** Mention menus (`#` and `@`) require a selected target project in the New Run modal (disabled when no project is selected) and an active Specify session in Run Details. `#` excludes the current target project, while `@` lists only non-ignored files in the active project repository or selected/run worktree via `git ls-files -co --exclude-standard -z` (with directory-walk fallback), validating any `work_dir` query parameter via `worktree.ValidateLinkedWorktree`.
