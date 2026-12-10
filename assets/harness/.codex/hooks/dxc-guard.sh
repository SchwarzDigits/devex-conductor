#!/usr/bin/env bash
set -euo pipefail

# Codex PreToolUse guard for dxc phase boundaries.
# Usage: dxc-guard.sh [spec|implement|review|coverage] (defaults to DXC_PHASE)

PHASE="${1:-${DXC_PHASE:-}}"
if [[ -z "$PHASE" ]]; then
  exit 0
fi
PHASE="$(printf '%s' "$PHASE" | tr '[:upper:]' '[:lower:]')"

INPUT="$(cat)"
TOOL_NAME="$(printf '%s' "$INPUT" | jq -r '.tool_name // ""' | tr '[:upper:]' '[:lower:]')"
FILE_PATH="$(printf '%s' "$INPUT" | jq -r '.tool_input.file_path // .tool_input.path // ""')"
COMMAND="$(printf '%s' "$INPUT" | jq -r '.tool_input.command // ""')"

normalize_path() {
  local p="$1"
  p="${p#"${PWD}/"}"
  p="${p#./}"
  printf '%s' "$p"
}

is_allowed_spec_path() {
  local rel
  rel="$(normalize_path "$1")"
  if [[ "$rel" == *".."* ]]; then
    return 1
  fi
  [[ "$rel" == docs/plans/* || "$rel" == docs/adr/* ]]
}

case "$PHASE" in
  metadata)
    echo "dxc-metadata is tool-free" >&2
    exit 2
    ;;
  finalize)
    if [[ -n "$FILE_PATH" || -n "$COMMAND" ]]; then
      echo "dxc-finalize is read-only" >&2
      exit 2
    fi
    ;;
  review)
    if [[ -n "$FILE_PATH" ]]; then
      rel="$(normalize_path "$FILE_PATH")"
      if [[ "$rel" == *".."* || "$rel" != docs/reviews/* ]]; then
        echo "dxc-review may only edit docs/reviews/** (got ${FILE_PATH})" >&2
        exit 2
      fi
    fi
    ;;
  coverage)
    if [[ "$TOOL_NAME" == "edit" || "$TOOL_NAME" == "write" || "$TOOL_NAME" == "multiedit" || "$TOOL_NAME" == "apply_patch" ]]; then
      echo "dxc-${PHASE} is read-only" >&2
      exit 2
    fi
    ;;
  spec)
    if [[ -n "$FILE_PATH" ]] && ! is_allowed_spec_path "$FILE_PATH"; then
      echo "dxc-spec may only edit docs/plans/** and docs/adr/** (got ${FILE_PATH})" >&2
      exit 2
    fi
    if [[ "$TOOL_NAME" == "bash" ]]; then
      if [[ "$COMMAND" =~ (^|[[:space:]\;\&\|])git[[:space:]]+(commit|push|merge|rebase)([[:space:]]|$) ]]; then
        echo "dxc-spec cannot commit, push, merge, or rebase" >&2
        exit 2
      fi
    fi
    ;;
  implement)
    if [[ "$TOOL_NAME" == "bash" ]]; then
      if [[ "$COMMAND" =~ (^|[[:space:]\;\&\|])git[[:space:]]+(commit|push|merge|rebase)([[:space:]]|$) ]]; then
        echo "dxc-implement cannot run git commit/push/merge/rebase" >&2
        exit 2
      fi
      if [[ "$COMMAND" =~ (^|[[:space:]\;\&\|])(go[[:space:]]+test|pytest|npm[[:space:]]+test|npm[[:space:]]+run[[:space:]]+test|pnpm[[:space:]]+test|pnpm[[:space:]]+run[[:space:]]+test|yarn[[:space:]]+test|yarn[[:space:]]+run[[:space:]]+test|bun[[:space:]]+test|vitest|jest|cargo[[:space:]]+test|dotnet[[:space:]]+test|task[[:space:]]+test|task[[:space:]]+unit-tests)([[:space:]]|$) ]]; then
        echo "dxc-implement cannot run test suites (Verify handles tests)" >&2
        exit 2
      fi
    fi
    ;;
esac

exit 0
