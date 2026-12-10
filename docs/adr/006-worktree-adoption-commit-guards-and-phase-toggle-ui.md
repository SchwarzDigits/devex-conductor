# ADR 006: Worktree Adoption, Commit Guards, and Phase Toggle UI

## Status

Accepted (2026-11-30)

## Context

`devex-commander` previously enforced that every run's `work_dir` match the `<REPO>--<BRANCH>` directory naming convention (ADR 002), could not adopt pre-existing linked worktrees or existing free local branches from the New Run dialog (ADR 003), did not check whether a repository had an initial commit before offering worktree-backed runs, and rendered workflow phase activation as a 3-way dropdown in a 2-column grid (ADR 005).

To support real-world developer workflows where worktrees or branches already exist outside `dxc`, prevent cryptic `git worktree add` failures on unborn repositories, surface missing worktrees in Global Runs, and streamline the Config dialog, these rules refine ADRs 002, 003, and 005.

## Rules & Solutions

- **Linked Worktree Adoption Without Naming Restriction ->** When adopting an existing worktree for a run (`POST /api/runs` with explicit `work_dir`), validate that `work_dir` is an active linked git worktree registered under `repo_dir` and distinct from `repo_dir`, without requiring the `<REPO>--<BRANCH>` directory naming convention. Newly created worktrees (for new branches or existing free local branches) continue to use `<REPO>--<BRANCH>`.
- **Uniform Worktree Deletion Lifecycle ->** Deleting a run via `DELETE /api/runs/{id}` removes its linked `work_dir` via `worktree.Remove` regardless of whether the worktree was created by `dxc` or adopted from an existing worktree.
- **Free Local Branch Eligibility ->** Only local branches (`refs/heads/*`) that are not currently checked out in the primary repository or in any linked git worktree are offered for existing-branch run creation.
- **Initial Commit Guardrail ->** A repository must have a valid `HEAD` commit (`git rev-parse --verify HEAD`) before runs can be launched. Enforce this in the projects API (`has_commits`), project cards, New Run modal, and `POST /api/runs`.
- **Missing Worktree Detection ->** Annotate runs in `/api/runs` and `/api/runs/{id}` with `worktree_exists` by verifying that `work_dir` exists on disk as a valid linked worktree, and surface a warning indicator in Global Runs and Run Details.
- **Vertical Phase Config with Resettable Boolean Toggle ->** Display phases stacked vertically with a `-90deg` rotated phase label on the left, a multi-column form on the right, and a boolean `OnyxSwitch` for phase activation. Toggling sets an explicit override, collapsing/hiding fields when disabled, while resetting the phase clears the override to restore dynamic inheritance from upstream defaults.
