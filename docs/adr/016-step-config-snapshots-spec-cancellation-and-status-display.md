# ADR 016: Effective Step Config Snapshots, Spec-Turn Cancellation, and Single-Chip Run Status

## Status

Accepted (2026-12-07)

## Context

Three behavioral and observability gaps existed in `devex-commander` run execution and status presentation:

1. **Missing Effective Step Config Visibility & History:** `GET /api/runs/{id}` returned only `active_phases` and `steps` with `harness`, omitting `model`, `effort`, `agent`, `mode`, and `commands`. Users could neither inspect the effective settings used per stepper phase nor see in the run dialog how configuration changed across Specify refinements or pipeline re-runs.
2. **Incomplete Cancellation for Specify Runs:** `RunDetailsView.vue` and `RunsView.vue` restricted cancellation to `status === "running"`, blocking cancellation during `waiting_approval` (including active Specify turns) and `pending`. On the server, `runSpecTurn` executed with `context.Background()` without registering a cancellable entry in `s.running`, preventing `POST /api/runs/{id}/cancel` from aborting active Specify subprocesses or preventing stale post-cancel state updates.
3. **Dual Chips in Global Runs Table:** `RunsView.vue` rendered both the `r.status` badge and the live `r.current_activity` pill side-by-side, displaying two simultaneous status indicators for a single run.

## Rules & Solutions

- **Per-Step Effective Config Recording (`StepConfig` & Schema v10) ->** `harness.StepConfig` (`harness`, `agent`, `model`, `effort`, `mode`, `commands`) is attached to `harness.EventStepStarted` (`Event.Config`, persisted in `events.payload_json`) and persisted on `StepRecord` in SQLite `steps` (via schema v10 columns `agent`, `model`, `effort`, `mode`, `commands_json`) for both `runSpecTurn` and `ExecuteWorkflowUseCase.Execute`. `GET /api/runs/{id}` additionally exposes `effective_phases` (resolving project overrides and `DetectVerifyCommands` fallback) and `active_step.config`.
- **Chronological Dialog Workflow Messages & Explicit `"default"` Display ->** On each `step_started` event carrying `config`, the UI appends an independent `workflow` message to the dialog timeline displaying the effective configuration for that turn (with `"default"` for unset optional fields `model`, `agent`, `effort`) so prior and new configurations remain visible across re-runs and config edits. Stepper items do not render configuration summaries.
- **Token-Guarded Specify Cancellation ->** `runSpecTurn` runs with a cancellable `context.Context` registered in `s.running[run.ID]` (using pointer-equality cleanup in `defer` so a finishing turn never removes a newer turn or pipeline entry) and aborts state mutation, step persistence, and follow-up notifications when `ctx.Err() != nil` or the run is already terminal.
- **Always-Cancellable Non-Terminal Runs ->** Both backend (`POST /api/runs/{id}/cancel`, rejecting only already-terminal runs unless already cancelled by user) and UI (`RunsView.vue`, `RunDetailsView.vue`) allow cancelling any non-terminal run (`pending`, `running`, `waiting_approval`), transitioning to `StatusFailed` with `last_error: "Cancelled by user"` per ADR 003.
- **Single Concrete State Chip in Global Runs ->** `RunsView.vue` displays at most one status/activity indicator per run row: the live `.activity-badge` when `r.current_activity` is active on a non-terminal run (`running` or `waiting_approval`), or the single `r.status` badge otherwise.
