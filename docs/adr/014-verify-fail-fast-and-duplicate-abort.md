# ADR 014: Verify Fail-Fast on Missing Commands and Consecutive Duplicate Failure Abort

## Status

Accepted (2026-12-03)

## Context

When `PhaseVerify` fails, `devex-commander` (`dxc`) normally loops back to `PhaseImplement` (up to `max_iterations`) so the coding agent can fix failing tests or lint issues. However, if verify tools are misconfigured (for example, missing binaries, permission errors, broken linter configs, or invalid CLI flags), or if an agent is stuck in a loop producing the exact same failure, looping back to `PhaseImplement` wastes LLM tokens and risks destructive code workarounds.

Comparing `verify.Result.OutputTail` or `FailureSummary()` directly across iterations would never detect consecutive identical failures because `verify-iter-<N>.log` includes RFC3339 timestamps, measured durations (`duration=...`), and iteration-specific log file paths (`verify-iter-<N>.log`), and tools themselves frequently emit ANSI escape sequences, timestamps, and wall-clock timings.

## Rules & Solutions

- **Immediate Fail-Fast on Exit Codes 126 and 127 ->** When `PhaseVerify` fails with shell exit code `126` (not executable) or `127` (command not found), `ExecuteWorkflowUseCase` marks `engine.StepOutcome.Fatal = true`. `engine.Advance` transitions the run directly to `StatusFailed` without calling `loopBackToImplement` or incrementing `Iteration`.
- **Normalized Command-Level Failure Fingerprinting ->** `verify.RunWithObserver` computes `Result.FailureFingerprint` as a deterministic SHA-256 hash over `(failed_command, exit_code, normalized_command_output)`, using only the failing command's raw combined stdout/stderr (`outBuf`) rather than `fullLog` or `OutputTail`. Normalization strips ANSI CSI/OSC escape sequences, normalizes `\r\n`/`\r` line endings, redacts ISO/RFC3339 timestamps and sub-second/decimal wall-clock duration tokens, trims per-line whitespace, and collapses repeated blank lines.
- **Always-Active Consecutive Duplicate Abort ->** `RunState.LastVerifyFingerprint` (persisted in SQLite `runs.last_verify_fingerprint`) tracks the fingerprint of the most recent verify failure in the active loop. If `PhaseVerify` fails consecutively with the same non-empty `VerifyFingerprint`, `engine.Advance` transitions the run directly to `StatusFailed` with a diagnostic `LastError` instead of looping back to `PhaseImplement`.
- **Reset on Pass and Manual Re-Run ->** `engine.Advance` clears `LastVerifyFingerprint` when `PhaseVerify` passes or when leaving `PhaseSpec`. `engine.PrepareResume` always clears `LastVerifyFingerprint` so that after fixing `.dxc.yaml` or the environment, a manual re-run executes cleanly at least once.
