# ADR 011: Granular Verify Tool Telemetry and Full-Iteration Log Preservation

## Status

Accepted (2026-12-03)

## Context

`devex-commander` (`dxc`) previously treated `PhaseVerify` as a single monolithic tool invocation (`tool_name: "verify"`, `tool_args: strings.Join(cmds, " && ")`). While `internal/verify` executed commands sequentially (`golangci-lint run`, `govulncheck ./...`, `go vet ./...`, `go test ./...`, etc.), no per-command progress events were emitted, leaving the UI activity indicator stuck on `verify` and recording raw output tails instead of per-tool status.

Additionally, on command failure, `verify.Run` populated `OutputTail` from only the failing command's buffer (`outBuf`), discarding the `$ <cmd>` header and all previously executed commands' outputs in `OutputTail`, while the UI only displayed the truncated `output_tail` instead of the complete `verify-iter-<N>.log` file.

## Rules & Solutions

- **Per-Command Verify Events via Port Callback ->** Keep `internal/pipeline` decoupled from `internal/verify` by passing an `onEvent func(VerifyToolEvent)` callback through `pipeline.Verifier.Run` and `adapters.VerifyAdapter`. Emit one `EventToolCall` when each command starts and one `EventToolResult` with a compact status summary (`passed (<duration>)` or `failed (exit <code>, <duration>)`) when it finishes, rather than storing raw command logs in SQLite `events`.
- **Wrapper-Aware Command Classification ->** `verify.ParseVerifyCommand` parses verify shell strings with quote awareness, skipping leading `KEY=VAL` assignments and combining wrapper executables with their subcommands (e.g., `go vet`, `go test`, `cargo clippy`, `npm test`, `npm run lint`, `uv run pytest`) into `ToolName` and remaining arguments into `ToolArgs` so distinct subcommands remain distinguishable in activity indicators.
- **Explicit Log Delimiters and Cumulative Preservation ->** `verify-iter-<N>.log` wraps every executed command in explicit start (`=== [<RFC3339>] [verify <i>/<N>] tool=<name> ===`) and end (`--- [<RFC3339>] [verify <i>/<N>] tool=<name> status=<passed|failed> exit_code=<code_int> duration=<dur> ---`) delimiters. Both passing and failing runs compute `OutputTail` from cumulative `fullLog` rather than the last command buffer alone.
- **Non-Streaming Full Log Retrieval ->** Verification logs do not stream live into the Verification Logs viewer during execution. After a verify step completes, the UI fetches the complete `verify-iter-<N>.log` via `GET /api/runs/{id}/verify-log`, which validates that `log_path` resides under `<work_dir>/.dxc/runs/` and falls back to `steps.output_tail` if the file or worktree is unavailable.
