# ADR 015: Dedicated Metadata and Finalize Phase Configurations, Agents, and Workflow-Ordered YAML

## Status

Accepted (2026-12-07)

## Context

Previously, `devex-commander` (`dxc`) reused `phases.spec` (`config.PhaseSpec`) for two distinct non-Specify LLM operations:
1. Pre-worktree run metadata derivation (`deriveBranchAndTitle` in `POST /api/runs`, ADR 012), which passed `Phase: config.PhaseSpec`, `Agent: pc.Agent`, `Model: pc.Model`, and hardcoded `Effort: "low"` with a silent `fsd` fallback to another interactive harness.
2. Commit message synthesis during `PhaseFinalize` (`synthesizeCommitMessage` in `internal/pipeline/pipeline.go`, ADR 009), which read `cfg.Phases[config.PhaseSpec]` and passed `Phase: config.PhaseSpec` without its own `harness`, `agent`, `model`, or `effort` settings.

Because both operations invoked `dxc/spec` (`dxc-spec`), users could not configure independent harnesses, models, effort levels, or dedicated read-only/tool-free agent roles for metadata classification or commit-message synthesis, and `ConfigModal.vue` did not expose those settings.

Additionally, `serializeSparseYAML` marshaled `map[config.PhaseName]*PhaseOverrideConfig` directly with `gopkg.in/yaml.v3`, which sorts map keys alphabetically (`coverage`, `finalize`, `implement`, `metadata`, `review`, `spec`, `verify`) rather than in workflow execution order. Furthermore, upgrading an existing workspace when new embedded harness agent files are introduced requires non-destructive supplementation so existing `.dxc.yaml` overrides and customized harness configurations are never overwritten.

## Rules & Solutions

- **Dedicated `metadata` and `finalize` Phase Configurations (Superseding PhaseSpec Reuse in ADR 009 and ADR 012) ->** `config.PhaseMetadata` (`"metadata"`) is added to `config.Config.Phases` alongside `config.PhaseFinalize` (`"finalize"`). Both default to `harness: "opencode"`, `effort: "low"`, `agent: ""`, and `model: ""` (with `finalize` additionally defaulting to `enabled: true` and `mode: "message"`). `deriveBranchAndTitle` reads `cfg.Phases[config.PhaseMetadata]` with `Phase: config.PhaseMetadata`, and `synthesizeCommitMessage` reads `cfg.Phases[config.PhaseFinalize]` with `Phase: config.PhaseFinalize`.
- **No `fsd` Harness on `metadata` or `finalize` ->** `config.Validate` rejects `harness: "fsd"` on `PhaseMetadata` and `PhaseFinalize`, `ConfigModal.vue` omits `FSD` from the harness selector for both phases, and runtime callers reject/skip `fsd` without silently falling back to `PhaseSpec` or another harness.
- **`metadata` Is Not a Toggleable Pipeline Step ->** `PhaseMetadata` exists solely for pre-run title/branch/worktree derivation. It has no enable/disable toggle in `ConfigModal.vue`, is excluded from `activePhases` (Run Detail stepper), and is never executed or transitioned by `engine.Advance`.
- **Dedicated Role Agents Across Interactive Harnesses ->** `sbx/harness/` defines `dxc/metadata` (`dxc-metadata`) as a tool-free/strictly non-mutating classification role and `dxc/finalize` (`dxc-finalize`) as a read-only commit-message synthesis role (with `dxc-commit-message` skill where supported, forbidding edits and git commits/pushes) across `opencode`, `claude`, `codex`, and `pi`, along with matching phase guards in `dxc-guard.sh` and `dxc-guard.ts`. When `agent` is empty (`""`), each harness resolves its native default (`dxc/metadata`, `dxc/finalize`, `dxc-metadata`, `dxc-finalize`), and `validateConfigAndAgents` validates custom agents for both `metadata` and `finalize` per ADR 007.
- **Workflow-Ordered YAML Serialization ->** All generated and saved `.dxc.yaml` files (`DefaultDXCYAML`, `InitWorkspace`, and `serializeSparseYAML`) emit `phases` keys in canonical workflow execution order (`metadata`, `spec`, `implement`, `review`, `verify`, `coverage`, `finalize`) using ordered `yaml.Node` mapping construction rather than unsorted Go map marshaling.
- **Non-Destructive Workspace Setup Supplementation ->** `HasHarnessFiles` verifies the presence of required per-phase agent files (including `metadata` and `finalize` across OpenCode, Claude, Codex, and Pi) so existing workspaces surface "Setup Workspace" when new agent roles are missing. When `InitWorkspace(targetDir, false)` runs on an existing workspace, it preserves all existing `.dxc.yaml` settings and customized harness files, adding only missing default config entries and missing agent profiles/files.
