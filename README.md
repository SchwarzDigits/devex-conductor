# DevEx Conductor (`dxc`)

**DevEx Conductor (`dxc`)** is an open-source, deterministic engineering workflow orchestrator for AI coding agents, licensed under the **Mozilla Public License 2.0 (MPL-2.0)** (`Copyright (c) 2026 Schwarz Digits KG`).

It pairs a Go CLI and Web UI Control Center with your existing AI coding harnesses (**OpenCode**, **Claude Code**, **Codex**, and **pi**) to run structured, resumable, multi-phase software engineering workflows in isolated Git worktrees.

## Core Philosophy: Native First, Orchestrator Optional

`dxc` is built around a simple principle: **skills and agents should work natively inside your favorite AI coding tool first, and `dxc` should orchestrate them deterministically when you want automation, isolation, and observability.**

- **Native First:** `dxc init` installs standard `SKILL.md` skills and harness-specific agent definitions into your workspace or repository. You can invoke them directly in OpenCode, Claude Code, Codex, or `pi` without running `dxc` at all.
- **Orchestrator Optional:** When you want end-to-end automation across planning, implementation, code review, shell verification, coverage checks, and Git finalization, `dxc` drives the 7-phase pipeline (`dxc run` or `dxc serve`) with SQLite persistence, live telemetry, and automatic retry loops.

## The 7-Phase Workflow

| Phase | Purpose | Default Harness | Notes |
| --- | --- | --- | --- |
| `metadata` | Derive a concise branch name and run title from the prompt | `opencode` | Runs before worktree creation |
| `spec` | Interactive or automated specification and implementation plan | `opencode` | Produces `docs/plans/<date>-<slug>.md` |
| `implement` | Execute the approved plan in the isolated worktree | `opencode` | Checks off plan items as completed |
| `review` | Independent code review against the plan and diff | `opencode` | Loops back to `implement` on findings |
| `verify` | Deterministic shell verification (build, lint, unit tests) | Shell (`verify` commands) | Fail-fast with duplicate-abort; writes `.dxc/runs/<run-id>/verify-iter-<n>.log` |
| `coverage` | Test coverage and gap analysis | `opencode` | Loops back to `implement` on missing coverage |
| `finalize` | Commit message synthesis, commit, or PR creation | `opencode` | Supports `message`, `commit`, `pr`, and `none` modes; optional `cleanup_artifacts` |

```mermaid
flowchart LR
    M[Metadata] --> S[Specify]
    S --> I[Implement]
    I --> R[Review]
    R -->|findings| I
    R -->|clean| V[Verify]
    V -->|fail| I
    V -->|pass| C[Coverage]
    C -->|gaps| I
    C -->|pass| F[Finalize]
```

### Verify Fail-Fast & Feedback Logs

During `verify`, `dxc` executes the configured shell commands in order, stops on the first failure, and writes structured failure output to `.dxc/runs/<run-id>/verify-iter-<n>.log`. If the exact same failure repeats across consecutive iterations, `dxc` aborts early to prevent infinite retry loops.

### Worktree Convention & Adoption

Every run executes in a dedicated side-by-side Git worktree named `../<REPO>--<BRANCH>` (for example, `../my-app--feat-auth`). You can also adopt an existing worktree or resume an interrupted run from any phase using `dxc resume <run-id> --from <phase>`.

## Native Usage Without `dxc`

After running `dxc init`, you can use the installed skills and agents directly in your preferred harness:

- **OpenCode:** Invoke `/dxc-spec`, `/dxc-implement`, `/dxc-review`, or `/dxc-coverage` in OpenCode V2.
- **Claude Code:** Use the generated `.claude/agents/` definitions with strict MCP configs and hooks.
- **Codex:** Use Codex profiles, hooks, and `.codex/` rules.
- **pi:** Use `pi` prompts, RPC mode, and guard extensions.
- **Standalone Verify:** Run `dxc verify` in any repository with `.dxc.yaml` to execute the configured verification commands without starting a full workflow run.

## Orchestrated Usage With `dxc`

### Prerequisites & Build From Source

- **Go:** 1.27+
- **Node.js & PNPM:** Node.js 22+ and `pnpm` (managed via `.mise.toml` or installed globally)
- **Task:** [go-task](https://taskfile.dev/) (`task`)

```bash
# Build the Onyx Vue 3 Web UI into web/dist
task build-ui

# Build the dxc binary (embeds web/dist)
go build -o dxc ./cmd/dxc
```

### Web UI Control Center (`dxc serve`)

Start the multi-project Web UI and API server:

```bash
dxc serve --addr :17480 --concurrency 4
```

Key capabilities:
- **Central Multi-Project Workspace:** Manage multiple Git repositories from a single workspace root with a Workspace Guard to prevent accidental runs outside configured bounds.
- **Project Favorites & Search:** Pin frequently used projects and filter repositories quickly.
- **Interactive `Specify` Chat:** Refine plans interactively with `#project` and `@file` mentions plus context file attachments.
- **Hierarchical `.dxc.yaml` Configuration UI:** Configure workspace-level defaults and per-project overrides with strict agent discovery.
- **Live Telemetry:** Stream real-time token usage, tool calls, and correlated tool-error logs via SSE.
- **PWA & Notifications:** Installable Progressive Web App shell with OS notifications on run completion or failure.

### CLI Command Reference

- `dxc serve [--addr :17480] [--concurrency 4]`: Start the Web UI and API server.
- `dxc init [--force]`: Initialize `.dxc.yaml`, `.agents/skills/`, and harness agent definitions. Use `--force` to overwrite existing `dxc-*` managed files.
- `dxc run [--plan <path>] [--from <phase>] [--branch <name>] [--note <text>] [--non-interactive]`: Start a new workflow run.
- `dxc resume <run-id> [--from <phase>] [--note <text>]`: Resume an existing or failed run.
- `dxc status`: Show recent runs and their current states.
- `dxc verify`: Run the configured `verify` shell commands in the current directory.

### `.dxc.yaml` Configuration Reference

```yaml
max_iterations: 5
cleanup_artifacts: true

phases:
  metadata:
    harness: opencode
    effort: low
  spec:
    harness: opencode
    agent: dxc-spec
    effort: medium
  implement:
    harness: opencode
    agent: dxc-implement
    effort: high
  review:
    harness: opencode
    agent: dxc-review
    effort: medium
  verify:
    enabled: true
    commands:
      - go vet ./...
      - go test ./...
  coverage:
    enabled: true
    harness: opencode
    agent: dxc-coverage
    effort: medium
  finalize:
    harness: opencode
    mode: commit # message | commit | pr | none
    effort: low
```

*(Note: `deliver` is accepted as a deprecated YAML compatibility alias for `finalize`.)*

## Extensibility: Custom Skills & Agents

- **Skills:** Place custom skills in `.agents/skills/<name>/SKILL.md` (project) or `~/.agents/skills/<name>/SKILL.md` (user). The `dxc-*` prefix is reserved for built-in `dxc` skills.
- **Agents:** `dxc` discovers custom agents per harness from their standard locations (`.opencode/agents/` for OpenCode, `.claude/agents/` for Claude Code, `.codex/config.toml` `[profiles.<name>]` for Codex, and `.pi/dxc-profiles.json` / `.pi/prompts/*.md` for `pi`).
- **Safe Re-initialization:** Running `dxc init --force` refreshes `dxc-*` managed skills and agents while preserving your custom skills (such as `custom/implement`).

## Architecture & Repository Layout

- `assets/`: Embedded harness agent, skill, prompt, and hook templates.
- `cmd/dxc/`: CLI entrypoint and command wiring.
- `internal/engine/`: Pure workflow state machine (`Advance`, `RunState`).
- `internal/config/`: `.dxc.yaml` parsing, hierarchical merging, and validation.
- `internal/pipeline/`: `ExecuteWorkflowUseCase` and consumer-owned ports.
- `internal/adapters/`: Bridges between infrastructure packages and `pipeline` ports.
- `internal/harness/`: Subprocess adapters for `opencode`, `claude`, `codex`, and `pi`.
- `internal/store/`: SQLite persistence for runs, steps, and telemetry.
- `internal/server/`: HTTP API, SSE streaming, and embedded Web UI serving.
- `web/`: Onyx + Vue 3 frontend (`pnpm` + `vite`).

## License

This project is licensed under the **Mozilla Public License 2.0 (MPL-2.0)** - see the [LICENSE](LICENSE) file for details.
