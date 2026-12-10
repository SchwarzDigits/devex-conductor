---
name: dxc-review-checklist
description: Read-only checklist for verifying implementation completeness against docs/plans/ and docs/adr/.
---

# Review Checklist

1. **Plan Coverage:** Check every `- [ ]` / `- [x]` item in the target `docs/plans/` file against `git diff` and the actual source files. Note: `Review` runs before `Verify`, so never fail a review solely because test/lint verification steps (`go test`, `go vet`, `npm test`, etc.) have not been executed yet.
2. **ADR Compliance:** Verify that every rule in referenced `docs/adr/` files is respected.
3. **Completeness:** Look for silent omissions, stubbed functions, `TODO` placeholders, or unreferenced dead code.
4. **Scope Discipline:** Flag unrelated changes outside the plan or unauthorized `git commit` / history mutations.
5. **Output:** Write detailed findings to `docs/reviews/review-iter-<N>.md` (or `docs/reviews/YYYY-MM-DD-<slug>.md`) and start your response directly with `VERDICT: PASS` or `VERDICT: FAIL` without preamble, followed by numbered `[HIGH|MEDIUM]` findings.
