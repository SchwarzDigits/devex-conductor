# ADR 018: System Harness Manifest Updates and Clean Finalize Output

## Status

Accepted (2026-12-07)

## Context

`InitWorkspace(targetDir, false)` previously skipped any existing file under `.opencode/`, `.claude/`, `.codex/`, `.pi/`, and `.agents/skills/` (ADR 015). As a result, updates to `dxc`-managed system agent prompts, skills, and guards never propagated to already-initialized workspaces unless the user ran a destructive `force=true` setup.

Additionally, models that emit intermediate narration or inline reasoning blocks in `EventTextDelta` (such as DeepSeek and Hy4) exposed two defects during `PhaseFinalize`:
1. `synthesizeCommitMessage` (`internal/pipeline/pipeline.go`) and `dxc-commit-message/SKILL.md` instructed the shell-less `dxc/finalize` agent to run `git status --short` and `git diff --stat`, prompting explanatory prose before or instead of tool calls.
2. `synthesizeCommitMessage` concatenated every `EventTextDelta` chunk across tool-call turns without resetting, causing pre-tool narration (for example, `"I'll inspect the plan first."`) to be fused onto the commit subject line.

## Rules & Solutions

- **Checksum-Tracked System Asset Updates (Refining ADR 015) ->** `InitWorkspace` records SHA-256 digests of all embedded `sbx.HarnessAssets` files in `<targetDir>/.dxc/harness-manifest.json`. `HasHarnessFiles` returns `false` (surfacing `needs_setup: true`) whenever required files/profiles are missing, the manifest is absent, or any embedded system asset hash differs from the manifest. On `InitWorkspace(targetDir, false)`, `dxc`-owned standalone files (`.opencode/agents/dxc/*`, `.claude/agents/dxc-*`, `.claude/commands/dxc-*`, `.claude/mcp/*`, `.claude/hooks/dxc-guard.sh`, `.codex/hooks/*`, `.codex/rules/dxc.rules`, `.codex/dxc-run-phase.sh`, `.codex/hooks.json`, `.pi/prompts/dxc-*`, `.pi/extensions/dxc-guard.ts`, `.pi/dxc-run-phase.sh`, and `.agents/skills/dxc-*`) are overwritten with the embedded defaults, while `.dxc.yaml` user overrides, custom non-`dxc-*` files/skills, and custom non-`dxc-*` profiles inside `.pi/dxc-profiles.json` and `.codex/config.toml` are preserved.
- **No Shell Instructions in `dxc/finalize` ->** Because `dxc/finalize` is strictly read-only without shell access (ADR 015), `synthesizeCommitMessage` and `dxc-commit-message/SKILL.md` must only instruct the agent to inspect the plan and workspace files with read-only file tools, never to run `git` shell commands.
- **Finalize Stream Isolation & Think-Block Stripping ->** `synthesizeCommitMessage` resets its accumulated `EventTextDelta` buffer whenever `EventToolCall` or `EventToolResult` is received so only the final post-tool commit message survives. `finalize.NormalizeCommitMessage` also strips `<think>...</think>` blocks before extracting the 72-character subject and wrapped body.
- **Output Discipline vs. Interactive `Specify` ->** Autonomous phase prompts (`metadata`, `implement`, `review`, `coverage`, `finalize`) prohibit narrating intermediate steps, tool calls, or reasoning. Interactive `spec` (`dxc/spec`, `dxc-spec`) remains free to explain its reasoning and questions to the user.
- **Test Execution Prohibition in `Implement` ->** `Implement` is forbidden from running any test suites or test runners (including flexible wrapper commands such as `task test`, `npm run test`, `vitest`, `bun test`, `make test`), enforced via both prompt instructions and guard hooks for common runners, while fast syntax/compile/type checks (`go build`, `tsc --noEmit`) remain permitted.
