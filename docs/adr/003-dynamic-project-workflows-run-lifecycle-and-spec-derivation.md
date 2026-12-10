# ADR 003: Dynamic Project Workflows, Run Lifecycle, and Spec Derivation

## Status

Accepted (2026-11-25)

## Context

In `devex-commander`, creating a run previously prompted developers for a git branch name in a modal window prior to run initiation. However, developers want to focus on specifying requirements rather than configuring git branches upfront. Worktree paths and branch names should instead be derived automatically from the initial task/spec description provided in the creation dialog.

Furthermore, developers could not abort long-running AI turns or delete completed/failed runs from the control plane. Deleting a run must also clean up the associated physical git worktree directory to prevent workspace clutter.

Finally, while projects could define custom phase toggles in `.dxc.yaml` (e.g., disabling `review` or enabling `coverage`), the UI stepper statically displayed all six standard phases regardless of configuration, and state-machine transitions in `server.go` defaulted to workspace root configs rather than honoring project-specific workflow overrides.

## Rules & Solutions

- **Automated Worktree and Branch Derivation from Spec ->** The new run dialog accepts only the target project and initial spec prompt. Git branch names (`feat/<slug>` or `fix/<slug>`), run titles, and isolated side-by-side worktrees (`<REPO>--<BRANCH>`) are derived deterministically from the spec description without requiring separate branch input.
- **Run Cancellation Semantics ->** Expose `POST /api/runs/{id}/cancel` to abort active runs. Active harness sessions, pipeline contexts, worktree mutexes, and concurrency semaphore slots must be immediately terminated and released. The run transitions to `StatusFailed` with `last_error: "Cancelled by user"`, preserving eligibility for subsequent re-entry (e.g., Specify refinement or Implement re-run).
- **Cascading Run and Worktree Deletion ->** Expose `DELETE /api/runs/{id}`. Deleting a run aborts any active process, cascades the deletion of events, steps, and run metadata in SQLite within a single transaction, and purges the physical git worktree from disk via `git worktree remove --force`. Missing or already removed worktrees must be handled gracefully without blocking database deletion.
- **Project-Derived Workflow Execution ->** Every run's phase state-machine (`engine.Advance`), harness execution settings, iteration limits, and verification commands must be derived from the target project's `.dxc.yaml` rather than the workspace-level fallback.
- **Dynamic Active Step Visualization ->** Expose the ordered list of enabled phases (`active_phases`) in `GET /api/runs/{id}`. The UI stepper must render only active phases, suppressing disabled steps (e.g., `coverage` by default, or disabled `review`/`deliver`) from the workflow progression display.
- **Phase-Scoped Abort Counter with Monotonic Real Iterations ->** Validation gates (`review`, `verify`, `coverage`) each maintain a phase-scoped abort counter (`phase_iteration`) capped at `max_iterations`. Advancing past a gate to the next phase (e.g., passing review to verify, or passing verify to coverage) resets `phase_iteration` to 0 for the subsequent gate. The global `iteration` counter increments monotonically across all feedback loops to reflect real total iterations without overwriting step logs or corrupting telemetry.
