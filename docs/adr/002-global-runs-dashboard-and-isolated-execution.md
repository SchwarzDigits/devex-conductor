# ADR 002: Global Runs Dashboard and Isolated Worktree Execution

## Status

Accepted (2026-11-25)

## Context

In multi-project workspaces managed by `devex-commander`, developer workflows require a centralized control plane. Previous implementations organized the user interface hierarchically under project folders, allowed runs to execute directly inside the primary repository without isolated worktrees, passed prompts via inline command-line arguments to some harnesses, and lacked real-time visual progress feedback during execution phases.

To enforce Clean Architecture boundaries, safe concurrent execution, and an ergonomic operator experience, the control plane must invert its information architecture to treat runs as global first-class citizens, mandate strict git worktree isolation for all runs, stream prompts via temporary file stdin pipes, and provide live high-level activity telemetry.

## Rules & Solutions

- **Global Run First-Class Dashboard ->** The primary view of `devex-commander` is a workspace-wide runs dashboard displaying active, pending, and completed runs across all projects. Project discovery and configuration management are segregated into a secondary view or drawer.
- **Mandatory Git Worktree Isolation ->** Every run must execute strictly in an isolated side-by-side git worktree (`<REPO>--<BRANCH>`). Executing directly in a primary project repository root is forbidden. If a worktree cannot be resolved or created via `worktree.Ensure`, the run must fail validation immediately.
- **Task-Derived Branch and Run Title ->** When initiating a run, the developer supplies the target project and the task prompt. The system automatically derives the run title and git branch slug (e.g., `feat/<slug>`) from the task prompt, eliminating manual branch entry while allowing optional customization.
- **Temporary File Piped Stdin for Harness Prompts ->** Harness prompt delivery must never pass prompt text as inline command-line arguments (`argv`). All harness adapters (`opencode`, `claude`, `codex`, `pi`) must write prompt content to a secure temporary file and pipe it directly to process `stdin` (`cmd.Stdin`), cleaning up the file upon process exit.
- **Lightweight Activity Pulse & Spinner ->** Real-time harness events (`tool_call`, `thinking`, `reasoning`, `step_started`) must be surfaced to the UI as concise activity pulses (e.g., active tool name, reasoning indicator) paired with animated progress spinners. Verbose tool inputs and outputs must not clutter the overview.
