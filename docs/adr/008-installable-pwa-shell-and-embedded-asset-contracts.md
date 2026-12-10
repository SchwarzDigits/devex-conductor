# ADR 008: Installable PWA Shell and Embedded Asset Contracts

## Status

Accepted (2026-12-01)

## Context

`devex-commander` (`dxc`) distributes its Onyx Vue 3 web control plane as a single Go binary via `embed.FS` (`web/embed.go` embedding `web/dist`). Turning the web app into an installable Progressive Web App (PWA) without adding external npm PWA plugins introduces specific HTTP serving, caching, and build-pipeline constraints:

1. Minimal Linux environments and containers often lack `.webmanifest` in `/etc/mime.types`, causing Go's `http.FileServer` to serve `manifest.webmanifest` with an unexpected `Content-Type` that browsers reject for PWA installation.
2. `internal/server/server.go` falls back to `/` (`index.html`) when a static file path is missing from `distFS`, which would silently mask missing icons, manifests, or service workers as HTTP 200 HTML responses.
3. Live workflow orchestration relies on REST mutations (`/api/*`) and Server-Sent Events (`/api/events`, `/api/runs/{id}/events`), which must never be intercepted or served stale by a Service Worker.
4. `Taskfile.yml` tracks `build-ui` inputs explicitly; omitting `web/public/**/*` causes `task build-ui` and `task build-sbx` to skip rebuilding `web/dist` when static PWA assets change.

## Rules & Solutions

- **Zero-Dependency Static PWA Assets ->** Place `manifest.webmanifest`, `sw.js`, and all SVG/PNG icons under `web/public/` so Vite copies them verbatim into `web/dist/` without adding npm packages that could break offline symlinked builds. Include `public/**/*` in `Taskfile.yml` `build-ui.sources`.
- **Explicit MIME and Cache Headers for PWA Entrypoints ->** In `internal/server/server.go`, serve `.webmanifest` with `Content-Type: application/manifest+json; charset=utf-8` and `Cache-Control: no-cache`, and serve `/sw.js` with `Cache-Control: no-cache` and `Service-Worker-Allowed: /`. Verify in `internal/server/server_test.go` that manifest, service worker, and icon routes return expected media types rather than the SPA `index.html` fallback.
- **UI-Shell-Only Service Worker Caching ->** `web/public/sw.js` caches only the static UI shell (`/`, `index.html`, `/manifest.webmanifest`, `/icons/*`, and hashed `/assets/*`). All `/api/` routes and non-GET requests are strictly network-only and never cached.
