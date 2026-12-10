# ADR 004: Project Favorites, Search, and Onyx Vue Frontend

## Status

Accepted (2026-11-25)

## Context

As multi-project workspaces in `devex-commander` grow to dozens of repositories and feature worktrees, developers need quick navigation to frequently used repositories and instant full-text filtering. Previously, the web UI rendered an unranked grid of all projects without search, favorite pinning, or fast selection in creation dialogs.

Furthermore, `devex-commander` delivered its user interface via a single embedded vanilla HTML/JS file (`web/index.html`). To align with Digital Foundation (DF) design standards and provide enterprise-grade ergonomics, accessibility, and UI components (such as styled inputs, badges, modals, and icon buttons), the control plane must migrate to a Vue 3 SPA powered by the Schwarz IT Onyx design system (`@sit-onyx/vue`, `@sit-onyx/icons`), while maintaining zero-external-dependency single-binary distribution via Go's `embed.FS`.

## Rules & Solutions

- **SQLite-Backed Workspace Favorites ->** Persist project favorites in the central workspace SQLite database (`.dxc/dxc.db`) via a dedicated table `project_favorites (project_id TEXT PRIMARY KEY, created_at TEXT NOT NULL)`. Expose `PUT /api/projects/{id}/favorite` to toggle or update favorite status.
- **Enriched Project Metadata ->** The project scanning layer (`workspace.ScanWorkspace`) and `/api/projects` endpoint must annotate each project with `is_favorite: bool`. When enumerating projects, favorites must sort ahead of non-favorites by default, followed by alphabetical name ordering.
- **Prioritized Run Initiation Dropdown ->** In the "New Run" modal, favorited projects must be pinned at the top of the project selector (e.g., grouped under a Favorites header or marked with star indicators) to minimize developer friction when launching runs.
- **Client-Side Real-Time Project Search ->** Implement instant, debounced client-side filtering across project names, filesystem paths, and active worktree branch names.
- **Vue 3 and Onyx Design System UI ->** Build the web user interface as a Vue 3 Single Page Application using `@sit-onyx/vue` and `@sit-onyx/icons`. Wrap the application within `<OnyxApp>` to inherit DF Onyx design tokens, typography, and dark/light color schemes.
- **Embedded SPA Distribution via Go ->** Bundle the Vue 3 + Onyx build output into `web/dist`. Embed the compiled bundle into the Go binary via `embed.FS` (`web/embed.go`), preserving the single-binary deployment model with seamless SPA fallback routing to `index.html`.
