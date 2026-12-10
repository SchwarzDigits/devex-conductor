# ADR 007: Strict Agent Discovery, Config Validation Surfacing, and Spec Refinement State

## Status

Accepted (2026-11-30)

## Context

`devex-commander` already stores an optional `agent` field per workflow phase in `.dxc.yaml` and forwards it to harness adapters via `SessionRequest.Agent`. However:
- Built-in defaults hardcoded `agent: dxc/<phase>` (OpenCode naming), causing `claude` and `codex` to receive invalid OpenCode agent names whenever only `harness` was overridden.
- The `pi` harness adapter ignored `req.Agent` and always resolved `dxc-<phase>`.
- `ConfigModal.vue` did not expose an `agent` selector, and no discovery mechanism existed to list valid local and user-global agents per harness.
- Broken `.dxc.yaml` files or stale agent references were silently ignored by status endpoints instead of alerting the user on the configuration controls.
- Re-entering Specify via "Refine Plan in Specify" (`from: "spec"`) preserved the previous `plan_path` while switching immediately to `waiting_approval`, causing the UI to display "Plan Ready for Review" and enable approval before Specify had performed any refinement.

## Rules & Solutions

- **Empty Default Agent for Harness-Dynamic Resolution ->** `config.Default()` and `workspace.DefaultDXCYAML` leave `agent` empty (`""`). Each harness adapter resolves `""` to its native phase default (`dxc/<phase>` for `opencode`; `dxc-<phase>` for `claude`, `codex`, and `pi`). When a project overrides a phase's `harness` to a different value than the workspace's `harness` without explicitly overriding `agent`, `effectiveProjectConfig` clears the inherited workspace `agent` so the project uses the new harness's default.
- **Strict Agent Discovery Without Free-Text Input ->** The config UI offers only `Default` (`""`) plus agents discovered for the phase's effective harness across project, workspace, and user-home locations (`.opencode/agents/**/*.md` and `opencode.json(c)` for `opencode`; `.claude/agents/*.md` for `claude`; `.codex/config.toml` `[profiles.*]` for `codex`; `.pi/dxc-profiles.json` and `.pi/prompts/*.md` for `pi`). Changing `harness` in the UI immediately resets `agent` to `""`, and `fsd` hides/disables agent selection.
- **Non-Blocking Config Validation and UI Error Surfacing ->** Workspace status (`GET /api/workspace/status`), project listing (`GET /api/projects`), and config endpoints (`GET .../config`) evaluate YAML/schema validity and verify that any non-empty `agent` exists in the discovered agents for its effective harness (and is never set on `fsd`). Invalid configurations return `config_error` without failing `GET` requests, highlight the corresponding "Workspace Config" or "Edit Config" button in danger state with an attention icon, and reject invalid saves with `400 Bad Request` on `PUT`.
- **Explicit Spec Refinement State Preserving Prior Plans ->** Entering Specify via `POST /api/runs/{id}/approve` with `from: "spec"` preserves any existing (possibly incomplete) plan file on disk and keeps `run.plan_path` intact, while setting `spec_refining: true` on `RunState`. While `spec_refining` is `true`, the UI displays Specify as actively refining rather than "Plan Ready for Review" and keeps pipeline approval disabled until a Specify turn creates or modifies a plan file in `docs/plans/` (or completes when no filesystem worktree is present).
