# ADR 005: Workspace Guardrails and Hierarchical Config UI

## Status

Accepted (2026-11-30)

## Context

`devex-commander` (`dxc serve`) can run either against an individual Git repository or at the root of a multi-project workspace directory. However, when started in an arbitrary directory that is neither a Git repository nor a multi-project parent containing Git repositories, `dxc` cannot manage worktrees or execute runs, leaving users in an unguided empty state.

Additionally, the "Setup Workspace" action was unconditionally displayed in the UI header regardless of whether workspace assets already existed. Furthermore, the global configuration (`.dxc.yaml`) was not automatically scaffolded on server startup, even though DevEx Commander relies on its presence.

Finally, configuration editing in the UI previously exposed only raw YAML text for individual projects, without support for central workspace configuration, structured form editing, or visualization of inherited defaults and override semantics.

## Rules & Solutions

- **Workspace Validity Detection ->** DevEx Commander classifies a workspace as valid if either the root directory is a Git repository (`.git` exists as a directory or gitdir file) or the workspace contains one or more primary Git projects as direct child directories (`ScanWorkspace` finds > 0 projects). If neither condition is met, the workspace is marked invalid.
- **Server CLI Warning for Invalid Workspaces ->** On server startup (`cmdServe`), if the workspace is invalid, emit a prominent warning to `os.Stderr` explaining that DevEx Commander requires a Git repository or multi-project parent directory to operate.
- **UI Workspace Guard Page ->** Expose `GET /api/workspace/status` returning workspace validity, paths, and setup requirements. If the workspace is invalid, the web UI replaces the standard tabs and actions with a dedicated workspace guard view detailing why the current path cannot be used and providing concrete commands for launching dxc correctly.
- **Automatic Global YAML Initialization ->** On server startup, if `<workspace>/.dxc.yaml` does not exist, automatically scaffold it using `workspace.DefaultDXCYAML` so that the global configuration template is always present.
- **Conditional Setup Workspace Action ->** Detect whether required harness assets (`.opencode/agents/dxc`, `.claude/agents`, `.agents/skills`) and `.dxc.yaml` exist. Only display the "Setup Workspace" action button in the UI header when required harness files or the global config are missing. Hide the button completely once setup is complete.
- **Central and Project Config Modals ->** Support editing both the central workspace configuration (`<workspace>/.dxc.yaml`) and project-specific configurations (`<project>/.dxc.yaml`) via a structured modal dialog without exposing raw YAML editing.
- **Structured Phase Configuration with Inherited Defaults ->** For each phase (`spec`, `implement`, `review`, `verify`, `coverage`, `finalize`), present phase toggles (enabled/disabled), harness selection, model, effort level, verify commands, and max iterations alongside their inherited defaults.
- **Dynamic Inheritance via Sparse YAML Storage ->** Selecting "Default" for any property or phase clears that explicit override from the target `.dxc.yaml`. Properties set to "Default" are omitted during serialization, ensuring that future upstream changes to workspace or system defaults propagate dynamically to projects and phases without requiring manual updates.
