---
name: dxc-adr-authoring
description: Format for recording hard architectural facts and binding constraints in docs/adr/NNN-<slug>.md during planning.
---

# ADR Authoring

## When to Write an ADR

- Record **only** hard architectural facts, binding constraints, protocol contracts, or non-obvious library quirks discovered during `Specify`.
- Do NOT create ADRs for trivial preferences or rules already enforced by linters/types.

## Format (`docs/adr/NNN-<slug>.md`)

Use American English and follow this exact structure:

```markdown
# ADR NNN: <Title>

## Status

Accepted (YYYY-MM-DD)

## Context

<Concise factual description of the constraint, boundary, or quirk.>

## Rules & Solutions

- **<Short Rule Name> ->** <Concrete rule, invariant, or required workaround.>
```
