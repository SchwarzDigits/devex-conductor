# ADR 010: Worktree-Scoped Run Context File Attachments

## Status

Accepted (2026-12-01)

## Context

Developers initiating a run in `devex-commander` (`dxc`) often need to provide visual or textual context beyond the prompt text, such as pasted UI screenshots, error logs, configuration files, or design specs. While OpenCode supports multimodal file inputs natively, `dxc` orchestrates multiple heterogeneous AI harnesses (`opencode`, `claude`, `codex`, `pi`, `fsd`) that receive prompts via standard input pipes (ADR 001, ADR 002) and operate inside isolated Git worktrees (`<work_dir>`).

To support clipboard image pasting, drag-and-drop, and file selection across all harnesses without breaking Git commits, polluting primary repositories, or bloating downstream phase prompts, `dxc` needs a unified storage, validation, and prompt-injection contract.

## Rules & Solutions

- **Worktree-Local Context Directory ->** Store run context attachments exclusively inside `<work_dir>/.dxc/context/`. Because `internal/finalize` excludes `.dxc` via `:!.dxc` during `commit` and `pr` modes and `DELETE /api/runs/{id}` removes the worktree, attachments remain available to agent file-reading tools without leaking into Git commits or persisting as orphaned files.
- **Validation Before Worktree Creation ->** `POST /api/runs` must support both `application/json` (for backward compatibility) and `multipart/form-data`. All uploaded files (count, per-file size, total size, file type, and sanitized filenames) must be validated before `worktree.Ensure` or `store.SaveRun` executes so invalid uploads return `400 Bad Request` without leaving orphaned worktrees or database records.
- **Harness-Agnostic File Reference in Specify Only ->** Files in `.dxc/context/` are passed to agents via relative path references in the `Specify` prompt (`runSpecTurn` and `BuildPhasePrompt` for `PhaseSpec`) rather than harness-specific binary CLI flags. `Specify` must distill relevant details from those files into `docs/plans/`, keeping `Implement`, `Review`, and `Coverage` prompts focused on the approved plan while files remain readable on disk if referenced.
- **Safe Serving for UI Preview ->** Serve stored context files via `GET /api/runs/{id}/context/{filename}` strictly from `<work_dir>/.dxc/context/` after single-segment filename validation (no path separators, `..`, or dotfiles), always setting `X-Content-Type-Options: nosniff`.
