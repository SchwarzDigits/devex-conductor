---
name: dxc-coverage-heuristics
description: Checklist for evaluating test coverage reports and test adequacy beyond raw line percentage.
---

# Coverage Evaluation Heuristics

1. **Scope:** Run or inspect coverage only for packages/modules modified in `git diff`.
2. **Branch & Edge-Case Adequacy:** Verify tests cover:
   - Happy paths and expected error paths
   - Nil/empty/zero-value inputs and boundary conditions
   - State-transition loop guards and error propagation
   - Invariants defined in `docs/plans/` and `docs/adr/`
3. **Output:** Start your response directly with `VERDICT: PASS` or `VERDICT: FAIL` without preamble, followed by numbered `<file:symbol> | Missing Case | Risk` gaps.
