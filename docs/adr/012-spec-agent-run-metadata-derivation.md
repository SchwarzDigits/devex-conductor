# ADR 012: Spec-Agent Run Metadata Derivation Without Heuristic Fallback

## Status

Accepted (2026-12-03)

## Context

`POST /api/runs` previously called `deriveBranchAndTitle` using a neutral harness session (`Phase: ""`, `Agent: ""`) with a 15-second timeout and silently fell back to a deterministic word-replacement heuristic (`workspace.DeriveBranchAndTitle`) whenever the LLM timed out, failed, or returned non-JSON output.

In practice (observed on `run-1796294302988197314`), a transient timeout or non-JSON response caused `POST /api/runs` to bypass the Spec agent (`dxc/spec`), truncate and word-translate the German prompt verbatim (`"On Verify würde ich gerne sehen welche Tools..."`), and create a worktree on disk with a broken mixed-language slug (`devex-commander--feat-verify-wuerde-ich-gerne`).

Additionally, auto-derived branch names could collide with pre-existing local branches or sibling worktree directories in `repoDir`.

## Rules & Solutions

- **Spec-Agent Metadata Synthesis Without Heuristic Fallback ->** When `POST /api/runs` must derive `branch` or `title` from a prompt, `deriveBranchAndTitle` invokes the configured `PhaseSpec` harness and agent (`Phase: config.PhaseSpec`, `Agent: pc.Agent`, `Model: pc.Model`, `Effort: "low"`) with a 60-second timeout. If `pc.Harness` is `"fsd"`, it selects the first registered interactive text harness (`opencode`, `claude`, `codex`, `pi`) with empty `Agent` and `Model`. Any missing adapter, session/stream error, timeout, or invalid JSON response aborts `POST /api/runs` with `502 Bad Gateway` before creating any git worktree or SQLite run record. Deterministic fallback (`workspace.DeriveBranchAndTitle`) is removed (superseding the deterministic derivation rule in ADR 003).
- **Tool-Free Single-Turn Classification Prompt ->** `workspace.BuildBranchAndTitlePrompt` explicitly instructs the Spec agent that this is a metadata-only classification step prior to worktree setup, forbidding tool calls, file inspection, git commands, plan authoring, clarifying questions, or verbatim/word-for-word prompt copying.
- **Suffix Deduplication Only for Auto-Derived Branches ->** `worktree.ResolveUniqueBranch` appends `-2`, `-3`, ... only when an auto-derived branch collides with an existing local branch (`refs/heads/<branch>`), an active worktree branch, or an existing `<REPO>--<BRANCH>` sibling directory. Explicitly user-provided `branch` values are preserved unchanged.
