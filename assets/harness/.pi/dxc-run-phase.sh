#!/usr/bin/env bash
set -euo pipefail

# Standalone wrapper to launch `pi` with a profile from `.pi/dxc-profiles.json`.
# Usage: dxc-run-phase.sh <metadata|spec|implement|review|coverage|finalize> [pi args...]

PHASE="${1:-}"
if [[ -z "$PHASE" ]]; then
  echo "Usage: $0 <spec|implement|review|coverage> [pi args...]" >&2
  exit 2
fi
shift

PROFILE="dxc-${PHASE}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROFILES_FILE="${PWD}/.pi/dxc-profiles.json"
if [[ ! -f "$PROFILES_FILE" ]]; then
  PROFILES_FILE="${SCRIPT_DIR}/dxc-profiles.json"
fi

if [[ ! -f "$PROFILES_FILE" ]]; then
  echo "dxc-profiles.json not found" >&2
  exit 1
fi

TOOLS=$(jq -r --arg p "$PROFILE" '.profiles[$p].tools // empty' "$PROFILES_FILE")
THINKING=$(jq -r --arg p "$PROFILE" '.profiles[$p].thinking // empty' "$PROFILES_FILE")
PROMPT_REL=$(jq -r --arg p "$PROFILE" '.profiles[$p].prompt // empty' "$PROFILES_FILE")

if [[ -z "$TOOLS" ]]; then
  echo "Unknown profile: $PROFILE" >&2
  exit 1
fi

ARGS=(--tools "$TOOLS")
if [[ -n "$THINKING" ]]; then
  ARGS+=(--thinking "$THINKING")
fi
if [[ -n "$PROMPT_REL" ]]; then
  PROMPT_PATH="${PWD}/.pi/${PROMPT_REL}"
  if [[ ! -f "$PROMPT_PATH" ]]; then
    PROMPT_PATH="${SCRIPT_DIR}/${PROMPT_REL}"
  fi
  if [[ -f "$PROMPT_PATH" ]]; then
    ARGS+=(--append-system-prompt "$PROMPT_PATH")
  fi
fi

EXT_PATH="${PWD}/.pi/extensions/dxc-guard.ts"
if [[ ! -f "$EXT_PATH" ]]; then
  EXT_PATH="${SCRIPT_DIR}/extensions/dxc-guard.ts"
fi
if [[ -f "$EXT_PATH" ]]; then
  ARGS+=(-e "$EXT_PATH")
fi

export DXC_PHASE="$PHASE"
exec pi "${ARGS[@]}" "$@"
