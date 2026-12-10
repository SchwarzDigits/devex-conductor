# ADR 009: Spec-Agent Commit Message Synthesis in Finalize

## Status

Accepted (2026-12-01)

## Context

`internal/finalize/finalize.go` previously generated commit messages deterministically by concatenating the plan title, the objective paragraph, and every completed `- [x]` item from `## Implementation Steps`. Because implementation plans list file-level tasks, this produced verbose commit bodies enumerating every modified file instead of concise, high-level Conventional Commits aligned with `AGENTS.md`.

At the same time, `internal/pipeline` must obey the Clean Architecture inward dependency rule (no direct imports of `internal/finalize`), and the `fsd` harness (`internal/harness/fsd`) runs a file-writing binary (`specification-writer-v2 --output <PlanPath>`) that cannot act as a plain-text commit message responder.

## Rules & Solutions

- **Spec-Agent Synthesis via Use Case Orchestration ->** During `PhaseFinalize` (for modes other than `none`), `internal/pipeline` invokes `cfg.Phases[config.PhaseSpec]` (defaulting harness to `opencode`, skipping `fsd`) to synthesize a plain-text Conventional Commit message from `run.PlanPath` and read-only git context, then passes the result through `pipeline.Finalizer` / `adapters.FinalizeAdapter` into `internal/finalize`.
- **Mandatory Plain-Text Normalization & Fallback ->** `internal/finalize` runs `NormalizeCommitMessage` on any agent-provided message to strip accidental Markdown/code fences, keep the subject within 72 characters, and wrap body lines at 72-character word boundaries. If no Spec harness is available, `fsd` is configured, or synthesis fails/returns empty, `finalize` falls back to deterministic `buildCommitMessage` using only the subject and concise objective summary, never concatenating `## Implementation Steps`.
