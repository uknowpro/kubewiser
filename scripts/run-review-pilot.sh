#!/usr/bin/env bash
set -euo pipefail

evaluate() {
  local base head profile result
  local -a provenance=()
  if ! base="$(realpath -e -- "$KW_BASE_ROOT")" || ! head="$(realpath -e -- "$KW_HEAD_ROOT")"; then
    echo 'Both review checkouts must exist.' >&2
    return 2
  fi
  if [[ "$KW_PROFILE" = /* || -z "$KW_PROFILE" ]]; then
    echo 'The profile must be a relative path in the base checkout.' >&2
    return 2
  fi
  profile="$(realpath -e -- "$base/$KW_PROFILE")" || return 2
  if [[ "$profile" != "$base/"* || ! -f "$profile" ]]; then
    echo 'The profile must resolve to a file inside the base checkout.' >&2
    return 2
  fi
  if [[ "$(git -C "$base" rev-parse HEAD)" != "$KW_BASE_SHA" ||
        "$(git -C "$head" rev-parse HEAD)" != "$KW_HEAD_SHA" ]]; then
    echo 'The review checkout SHAs do not match the pull request.' >&2
    return 2
  fi

  if [[ -n "${KW_GITHUB_REPOSITORY:-}" || -n "${KW_GITHUB_PR:-}" ||
        -n "${KW_GITHUB_RUN_ID:-}" || -n "${KW_GITHUB_RUN_ATTEMPT:-}" ]]; then
    provenance=(--github-repository "${KW_GITHUB_REPOSITORY:-}" --github-pr "${KW_GITHUB_PR:-}"
      --github-run-id "${KW_GITHUB_RUN_ID:-}" --github-run-attempt "${KW_GITHUB_RUN_ATTEMPT:-}")
  fi
  result=0
  "$KW_BINARY" review run --profile "$profile" --before-root "$base" --after-root "$head" \
    --before-ref "$KW_BASE_SHA" --after-ref "$KW_HEAD_SHA" --output "$KW_OUTPUT" "${provenance[@]}" || result=$?
  if [[ "$result" != 0 && "$result" != 1 ]]; then
    echo 'Kubewiser could not complete the review.' >&2
    return 2
  fi
  "$KW_BINARY" review verify --bundle "$KW_OUTPUT" >/dev/null
  cat -- "$KW_OUTPUT/summary.md" >> "$GITHUB_STEP_SUMMARY"
  printf 'review_code=%s\n' "$result" >> "$GITHUB_OUTPUT"
}

conclude() {
  case "$KW_MODE:$KW_REVIEW_CODE" in
    observe:0|observe:1|block:0) return 0 ;;
    block:1) echo 'Kubewiser blocked this change. See the review bundle.' >&2; return 1 ;;
    *) echo 'Invalid review mode or missing review result.' >&2; return 2 ;;
  esac
}

case "${1:-}" in
  evaluate) evaluate ;;
  conclude) conclude ;;
  *) echo 'Expected evaluate or conclude.' >&2; exit 2 ;;
esac
