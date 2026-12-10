#!/usr/bin/env bash
set -euo pipefail

# Standalone wrapper to launch `codex` with a dxc phase profile and DXC_PHASE guard.
# Usage: dxc-run-phase.sh <spec|implement|review|coverage> [codex args...]

PHASE="${1:-}"
if [[ -z "$PHASE" ]]; then
  echo "Usage: $0 <spec|implement|review|coverage> [codex args...]" >&2
  exit 2
fi
shift

case "$PHASE" in
  metadata|spec|implement|review|coverage|finalize) ;;
  *)
    echo "Unknown phase: $PHASE (expected metadata|spec|implement|review|coverage|finalize)" >&2
    exit 2
    ;;
esac

export DXC_PHASE="$PHASE"
exec codex --profile "dxc-${PHASE}" "$@"
