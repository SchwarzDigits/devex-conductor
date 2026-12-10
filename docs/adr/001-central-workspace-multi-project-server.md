# ADR 001: Central Workspace Multi-Project Server

## Status

Accepted (2026-11-25)

## Context

`devex-commander` (`dxc serve`) was initially started inside an individual project repository, locking the server instance and SQLite store to a single repository scope. To manage multiple software projects and feature branches from a unified developer control plane, `dxc serve` must run at the root of a multi-project workspace folder.

The workspace folder contains both primary project repositories and side-by-side git worktrees (`<REPO>--<BRANCH>`). The server must automatically differentiate primary repositories from worktrees, associate worktrees with their parent projects, isolate concurrent execution per worktree while throttling global concurrency, and provide token statistics without cost modeling.

## Rules & Solutions

- **Direct Subdirectory Discovery ->** Scan only direct child directories of the workspace root. Distinguish primary repositories (`.git` is a directory or root gitdir) from worktrees (`.git` is a file containing `gitdir:` pointing to a main repo). Associate detected worktrees with their corresponding primary project based on git metadata and `git worktree list`.
- **Top-Level Project Representation ->** Present only primary projects at the top level of the API and UI. Worktrees and active runs are displayed nested under their respective primary project.
- **Centralized Workspace Persistence ->** Maintain a single SQLite database at the workspace root (`.dxc/dxc.db`). Include `project_id` and `project_name` columns on `runs` to track runs across all projects without separate database locks.
- **Per-Worktree Execution Mutex ->** Allow multiple projects and multiple worktrees within the same project to execute in parallel, but strictly enforce a mutual exclusion lock per worktree path (`work_dir`). Prevent multiple concurrent runs on the same worktree or branch.
- **Global Concurrency Semaphore ->** Enforce a configurable execution concurrency limit (default: 4 concurrent runs) across the entire server. Additional runs remain in `waiting` or `queued` state until an execution slot is freed.
- **Project-Specific Configuration & Management ->** Read and write configuration from `{repo_dir}/.dxc.yaml`. Provide `/api/projects/{id}/config` endpoints (GET and PUT) to allow viewing and editing project settings directly from the web interface.
- **Token Usage Telemetry Without Costs ->** Capture, persist, and expose token usage counts (`input_tokens`, `output_tokens`, `cache_read`, `cache_write`) across all AI harnesses and pipeline phases. Exclude financial cost calculations (`cost_usd`) from run metrics and the user interface.
- **Central Harness Configuration Injection ->** Run `dxc init` at the central workspace root. For harnesses that search ancestor directories (e.g., OpenCode), configurations in `.opencode/` are discovered automatically. For harnesses that restrict config search to the target git repository (Claude, Codex, Pi), dxc injects explicit environment variables (`CLAUDE_CONFIG_DIR`, `CODEX_CONFIG_DIR`, `PI_CONFIG_DIR`) pointing to the central workspace root into the subprocess environment.
- **Piped Prompt Delivery ->** Do not pass prompt texts as CLI arguments (`argv`). Stream prompts into harness subprocesses via standard input (`cmd.Stdin`) or piped prompt files to eliminate shell-escaping issues, preserve multiline indentation/whitespace, and avoid system `ARG_MAX` limits and process-table leakage.
- **Optional Workspace Harness Init with Clean Reinstall ->** `dxc init` is optional and non-blocking for existing global harness environments. It can be triggered via CLI or directly from the Web UI (`POST /api/workspace/init`). When triggered with reset/force, existing dxc harness configurations and agent templates (`.opencode/agents/dxc`, `.claude/agents`, `.codex/`, `.pi/`, `.agents/skills/dxc*`) are cleanly wiped and freshly recreated from embedded assets (`sbx.HarnessAssets`) to eliminate stale configuration artifacts.
