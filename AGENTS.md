# Architectural Guardrails & Standards

`devex-conductor` (`dxc`) is a CLI and workflow orchestrator (SQLite, Git worktrees, and subprocess AI harnesses) that follows pragmatic Clean Architecture principles in Go.

## 1. Layering & Dependency Rule

Dependencies point strictly inward:

- **Delivery (`cmd/dxc`, `internal/server`):** CLI commands, HTTP handlers, and SSE streaming. Depend on Use Cases (`internal/pipeline`) via function types (e.g., `pipeline.ExecuteWorkflowFunc`) and wire concrete adapters at startup.
- **Infrastructure & Adapters (`internal/adapters`, `internal/store`, `internal/verify`, `internal/deliver`, `internal/worktree`, `internal/harness/*`, `internal/workspace`):** Concrete implementations of persistence, shell verification, delivery, Git worktrees, workspace discovery, and AI harness subprocesses. `internal/adapters` bridges infrastructure packages to Use Case ports and enforces interface compliance at compile time (`var _ pipeline.RunStore = (*StoreAdapter)(nil)`).
- **Use Cases & Ports (`internal/pipeline`):** Application orchestration (`ExecuteWorkflowUseCase`). Must never import concrete infrastructure packages (`store`, `verify`, `deliver`, `worktree`).
- **Domain (`internal/engine`, `internal/config`):** Pure state-machine transitions (`engine.Advance`), domain validation (`RunState.Validate`, `RunState.IsTerminal`), and configuration types.

## 2. Explicit Type Separation & Mapping

- Keep domain structs (`engine.RunState`, `config.Config`), HTTP request/response payloads (`internal/server`), and SQLite persistence records (`internal/store`) separate.
- Map explicitly across layer boundaries using dedicated input/DTO structs (e.g., `pipeline.StepRecord`, `pipeline.VerifyResult`).
- Enforce invariants directly on domain types (`RunState.Validate()`, `RunState.IsTerminal()`).

## 3. Ports, Constructors, and Dependency Injection

- **Consumer-Owned Ports:** Define interfaces where they are consumed (`internal/pipeline/ports.go`: `RunStore`, `HarnessProvider`, `Verifier`, `Deliverer`, `WorktreeResolver`) rather than on the producer side.
- **Constructors:** Use `New...` constructors returning pointers (e.g., `NewExecuteWorkflowUseCase(...) *ExecuteWorkflowUseCase`).
- **Function Types:** Expose `type ...Func` signatures to delivery layers (`server.Server`) for decoupled wiring and testing.
- **Compile-Time Interface Checks:** Verify adapter implementations at compile time (`var _ Interface = (*Struct)(nil)`).

## 4. Testing Standards

- **Domain & Use Cases:** Unit tests are mandatory for `internal/engine`, `internal/config`, and `internal/pipeline`. Test `pipeline` use cases with in-memory fake ports (`fakeRunStore`, `fakeReviewAdapter`) so core logic runs in milliseconds without SQLite or filesystem side effects.
- **Infrastructure & Delivery:** Cover `internal/store`, `internal/worktree`, `internal/verify`, `internal/deliver`, and `internal/server` HTTP handlers with integration tests.
- **No Unit of Work for Single-Store Operations:** SQLite writes in `internal/store` are localized; do not wrap read queries or single-repository operations in transactions unless multi-step atomicity is required.

## 5. Error Handling & Logging Discipline

- Log internal errors and unexpected precondition conflicts with relevant entity/run IDs.
- Avoid noisy error logs on routine 4xx / not-found cases.
- Always wrap errors with context (`fmt.Errorf("...: %w", err)`) at layer boundaries.

## 6. Comments & Formatting

- Write all code comments, documentation, and artifacts in American English.
- Avoid excessive or self-explanatory comments; prioritize self-documenting code.
- Do not add AI-generated comment headers or conversational commentary.
- Never use em dashes; use commas or hyphens instead.

## 7. Self-Verification Checklist

Before finishing any change, verify:
- [ ] Dependencies point strictly inward; `internal/pipeline` does not import concrete infrastructure packages.
- [ ] All new adapters have compile-time interface assertions (`var _ ... = (*...)(nil)`).
- [ ] Domain invariants and config validation are covered by unit tests.
- [ ] No em dashes appear in comments, docs, or UI copy.
- [ ] `go vet ./...` and `go test ./...` pass.
