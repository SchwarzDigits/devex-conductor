# ADR 017: Harness Tool Error Correlation and Plain-Text System/Workflow Dialog Rendering

## Status

Accepted (2026-12-07)

## Context

Two observability and formatting issues affected the `RunDetailsView.vue` dialog and `Recent Tool Activity` panel:

1. **Unlinked Harness Tool Errors:** When a harness tool invocation failed (e.g., OpenCode tool error, Claude `tool_result` with `is_error`, Pi `tool_execution_end` with `isError`), the dialog rendered a `SYSTEM` error message without any visual link to the corresponding `tool_call` row in `Recent Tool Activity`. Additionally, `harness.Event` lacked a `tool_call_id` field to disambiguate multiple invocations of the same tool, and `internal/pipeline` / `internal/server` rely on `ev.ToolName == ""` to distinguish step-fatal errors from recoverable tool errors.
2. **Markdown Corruption of System Logs:** Passing `system` and `workflow` dialog messages through `renderMarkdown(...)` caused raw log output (such as verify `--- [...] ---` delimiters, `#` comments, underscored identifiers, and multi-line stack traces) to be rendered as horizontal rules, headings, italics, or collapsed whitespace.

## Rules & Solutions

- **Non-Fatal Tool Error Contract (`ToolName != ""` + `ToolCallID`) ->** Harness adapters (`opencode`, `claude`, `pi`) emit `harness.EventError` for failed tool calls with `ToolName` populated (resolved via `ToolCallID` lookup when omitted on result blocks) and `ToolCallID` set on `EventToolCall`, `EventToolResult`, and `EventError` (plus `ToolCallID` on `codex` `command_execution` events). Non-tool/step-fatal errors (`verify`, `finalize`, HTTP/session errors) MUST keep `ToolName` empty so `pipeline.go` and `server.go` preserve fatal vs. recoverable error semantics and the UI only links harness tool errors.
- **Earlier-Row Telemetry Matching ->** In `RunDetailsView.vue`, a `system` error message links to `Recent Tool Activity` only when `ev.tool_name` is present and a corresponding entry exists in `telemetryEvents`. Correlation matches by `tool_call_id` first (preferring the earlier `tool_call` row over `tool_result`), falling back to the most recent matching `tool_call` (then `tool_result`) with the same `tool_name` and `phase`. Consecutive identical errors merged with `(×N)` retain/update the link to the latest matching row; non-tool errors hide the info button.
- **Plain-Text Rendering for `system` & `workflow` Bubbles ->** Only `user` and `assistant` dialog messages use `renderMarkdown`. `system` and `workflow` messages render via Vue text interpolation with `white-space: pre-wrap`, keeping `Error:` as a structured template prefix rather than embedded Markdown (`**Error:**`).
