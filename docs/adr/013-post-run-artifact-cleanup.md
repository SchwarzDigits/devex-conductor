# ADR 013: Post-Run Cleanup of Run-Created Plans and Reviews

## Status

Accepted (2026-12-03)

## Context

`devex-commander` (`dxc`) creates temporary workflow handoff files during a run: implementation plans under `docs/plans/` (authored during `Specify`) and iteration review findings under `docs/reviews/` (authored during `Review`). Previously, these files remained in the worktree after a run succeeded, cluttering the working tree or getting committed into feature branches and pull requests when `Finalize` ran in `commit` or `pr` mode.

At the same time, repositories (including `devex-commander` itself) may already contain historical committed plans or reviews, or users may start a run against an existing plan (`--plan`) or adopted worktree containing pre-existing untracked files. Deleting all files in `docs/plans/` and `docs/reviews/` indiscriminately would destroy unrelated or pre-existing files, and deleting artifacts before `StatusCompleted` would break `Finalize` commit message synthesis or lose artifacts if a later phase fails.

## Rules & Solutions

- **Run-Scoped Artifact Tracking ->** Track only `.md` files newly created in `docs/plans/` and `docs/reviews/` during the run in `RunState.CreatedArtifacts` (persisted in SQLite `runs.created_artifacts_json` and preserved across `engine.PrepareResume`). Snapshot existing files before `Specify` turns (`runSpecTurn`, `runInteractiveSpec`) and pipeline AI steps (`Execute`), and record newly created paths (or untracked `.md` files in `docs/plans/` and `docs/reviews/` when `Specify` creates a new worktree). Never delete pre-existing tracked or untracked plans/reviews, `docs/adr/`, or `.dxc/context/`.
- **Post-Completion Cleanup Across All Pipeline Shapes ->** Execute artifact cleanup in `ExecuteWorkflowUseCase.Execute` immediately after `engine.Advance` transitions the run to `engine.StatusCompleted` (regardless of which phase was the final enabled phase) when `cfg.ShouldCleanupArtifacts()` is `true`. Never delete artifacts when a run ends in `StatusFailed`, `StatusWaiting`, or cancellation. Preserve `RunState.PlanPath` in SQLite as historical metadata.
- **Finalize Pathspec Exclusion ->** When `cfg.ShouldCleanupArtifacts()` is `true` and `PhaseFinalize` runs in `commit` or `pr` mode, `Execute` passes `run.CreatedArtifacts` as exclusion pathspecs (`:(exclude,literal)<path>`) to `finalize.Run` for both `git status --porcelain` and `git add -A`. This keeps `run.PlanPath` readable for commit message synthesis and fallback, excludes temporary artifacts from the commit/PR, preserves them if `Finalize` fails, and leaves `git status` clean once post-completion cleanup deletes them from disk.
- **Sparse Config Toggle (`cleanup_artifacts`) ->** Expose `cleanup_artifacts` (`*bool`, defaulting to `true` via `Config.ShouldCleanupArtifacts()`) in `.dxc.yaml`, `StructuredConfigDTO`, and the UI General Settings card in `ConfigModal.vue`, following ADR 005 sparse YAML override and inheritance semantics.
