#!/usr/bin/env bash
set -euo pipefail

freshness_failure() {
  local message="$1"
  printf '%s\n' "$message" >&2
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    {
      printf '## Kubewiser PR revision check failed\n\n%s\n\n' "$message"
      printf '%s\n' 'Use a review for the current PR revisions. If this attempt already uploaded a bundle, keep it as evidence for the revisions it recorded.'
    } >> "$GITHUB_STEP_SUMMARY"
  fi
}

freshness() {
  local response
  local -a current
  if [[ ! "${KW_GITHUB_REPOSITORY:-}" =~ ^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$ ||
        ! "${KW_GITHUB_PR:-}" =~ ^[1-9][0-9]*$ || -z "${KW_BASE_BRANCH:-}" ||
        ! "${KW_BASE_SHA:-}" =~ ^[0-9a-f]{40}$ || ! "${KW_HEAD_SHA:-}" =~ ^[0-9a-f]{40}$ ]]; then
    freshness_failure 'Missing or invalid pull request identity.'
    return 2
  fi
  if ! response="$(gh api --hostname github.com "repos/$KW_GITHUB_REPOSITORY/pulls/$KW_GITHUB_PR" \
      --jq '[.state, .base.ref, .base.sha, .head.sha] | .[]')"; then
    freshness_failure 'Could not verify the current pull request. Check connectivity and contents: read for the workflow token.'
    return 2
  fi
  mapfile -t current <<< "$response"
  if [[ "${#current[@]}" != 4 || ! "${current[2]}" =~ ^[0-9a-f]{40}$ ||
        ! "${current[3]}" =~ ^[0-9a-f]{40}$ ]]; then
    freshness_failure 'GitHub did not return the current pull request revisions.'
    return 2
  fi
  if [[ "${current[0]}" != open ]]; then
    freshness_failure 'The pull request is no longer open.'
    return 2
  fi
  if [[ "${current[1]}" != "$KW_BASE_BRANCH" || "${current[2]}" != "$KW_BASE_SHA" ]]; then
    freshness_failure 'The base branch or commit changed. Update the pull request and start a review for the new revisions.'
    return 2
  fi
  if [[ "${current[3]}" != "$KW_HEAD_SHA" ]]; then
    freshness_failure 'The candidate commit changed. Use the review run for the latest commit.'
    return 2
  fi
}

checkout_failure() {
  local side="$1" sha="$2"
  if [[ "$side" != base && "$side" != candidate || ! "$sha" =~ ^[0-9a-f]{40}$ ]]; then
    echo 'Invalid checkout failure details.' >&2
    return 2
  fi
  printf '::error::Could not check out the %s commit %s. See the checkout log and recovery steps in the run summary.\n' "$side" "$sha"
  {
    printf '## Kubewiser checkout failed\n\nCould not check out the %s commit `%s`. This attempt produced no bundle.\n\n' "$side" "$sha"
    printf '%s\n' 'Check the failed checkout log for repository access or fetch errors. Rerun the workflow if the PR still has the same base and candidate revisions and the commit is reachable. If the revisions changed, use a new review for the current PR.'
  } >> "$GITHUB_STEP_SUMMARY"
}

artifact_link() {
  local url="${KW_ARTIFACT_URL:-}" repository="${KW_GITHUB_REPOSITORY:-}"
  if [[ ! "$url" =~ ^https://github\.com/([a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+)/actions/runs/([1-9][0-9]*)/artifacts/[1-9][0-9]*$ ||
        "${BASH_REMATCH[1],,}" != "${repository,,}" || "${BASH_REMATCH[2]}" != "${KW_GITHUB_RUN_ID:-}" ]]; then
    echo '::warning::Could not add the download link. Open the Artifacts section of this run.'
    return
  fi
  local digest="${KW_ARTIFACT_DIGEST:-}" run="${KW_GITHUB_RUN_ID:-}"
  local pr="${KW_GITHUB_PR:-}" attempt="${KW_GITHUB_RUN_ATTEMPT:-}"
  local check_run="${KW_CHECK_RUN_ID:-}" schema=v1
  local base="${KW_BASE_SHA:-}" head="${KW_HEAD_SHA:-}" engine="${KW_TOOL_COMMIT:-}"
  digest="${digest#sha256:}"
  {
    printf '### Download the bundle for the recorded revisions\n\n[kubewiser-network-review](%s)\n' "$url"
    printf '\nThis bundle describes the base and candidate recorded by this attempt. Check the PR revision result before using it for the current change.\n'
    printf '\nTo retain this evidence, save the ZIP and its verification JSON before re-running all jobs for this workflow.\n'
    if [[ "$digest" =~ ^[0-9a-f]{64}$ ]]; then
      printf '\nGitHub artifact SHA-256 `%s`\n' "$digest"
      if [[ "$pr" =~ ^[1-9][0-9]*$ && "$attempt" =~ ^[1-9][0-9]*$ &&
            "$base" =~ ^[0-9a-f]{40}$ && "$head" =~ ^[0-9a-f]{40}$ &&
            ( -z "$engine" || "$engine" =~ ^[0-9a-f]{40}$ ) &&
            ( ! -v KW_CHECK_RUN_ID || "$check_run" =~ ^[1-9][0-9]*$ ) ]]; then
        if [[ -n "$check_run" ]]; then schema=v2; fi
        printf '\nCopy this JSON from the original run summary to expected-review.json.\n\n'
        printf '```json\n{\n'
        printf '  "schema_version": "%s",\n  "archive_sha256": "%s",\n' "$schema" "$digest"
        if [[ -n "$check_run" ]]; then
          printf '  "check_run_id": %s,\n' "$check_run"
        fi
        printf '  "before_ref": "%s",\n  "after_ref": "%s",\n' "$base" "$head"
        if [[ -n "$engine" ]]; then
          printf '  "tool_commit": "%s",\n' "$engine"
        fi
        printf '  "github": {"repository": "%s", "pull_request": %s, "run_id": %s, "run_attempt": %s}\n' \
          "$repository" "$pr" "$run" "$attempt"
        printf '}\n```\n'
      fi
    fi
  } >> "$GITHUB_STEP_SUMMARY"
}

artifact_failure() {
  local verdict
  case "${KW_REVIEW_CODE:-}" in
    0) verdict=passed ;;
    1) verdict=blocked ;;
    *) echo 'Missing or invalid review result for the failed upload.' >&2; return 2 ;;
  esac
  echo '::error::The verified bundle upload failed. See the artifact upload step.'
  {
    printf '## Kubewiser bundle upload failed\n\n'
    printf 'The review completed with gate status **%s**. GitHub did not confirm the bundle upload. This check failed during artifact transfer.\n\n' "$verdict"
    printf '%s\n' 'Check the Upload the verified bundle step and the Artifacts section for this attempt. Use a verified team archive if available. Rerun eligible jobs if the base and candidate revisions still match. Use a new review if either revision changed.'
  } >> "$GITHUB_STEP_SUMMARY"
}

review_execution_failure() {
  local reason="$1"
  printf '%s\n' "$reason" >&2
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '## Kubewiser review execution failed\n\n%s\n\n%s\n' "$reason" \
      'See the Evaluate and verify the review step for details.' >> "$GITHUB_STEP_SUMMARY"
  fi
}

evaluate() {
  local base head profile result artifact_name=""
  local -a provenance=()
  if [[ -v KW_CHECK_RUN_ID ]]; then
    if [[ ! "$KW_CHECK_RUN_ID" =~ ^[1-9][0-9]*$ || ! "${KW_GITHUB_RUN_ATTEMPT:-}" =~ ^[1-9][0-9]*$ ]]; then
      review_execution_failure 'The runner did not provide a valid check run ID and attempt for the bundle upload.'
      return 2
    fi
    artifact_name="kubewiser-network-review-attempt-$KW_GITHUB_RUN_ATTEMPT-check-$KW_CHECK_RUN_ID"
  fi
  if ! base="$(realpath -e -- "$KW_BASE_ROOT")" || ! head="$(realpath -e -- "$KW_HEAD_ROOT")"; then
    review_execution_failure 'Both review checkouts must exist.'
    return 2
  fi
  if [[ "$KW_PROFILE" = /* || -z "$KW_PROFILE" ]]; then
    review_execution_failure 'The profile must be a relative path in the base checkout.'
    return 2
  fi
  if ! profile="$(realpath -e -- "$base/$KW_PROFILE")" ||
     [[ "$profile" != "$base/"* || ! -f "$profile" ]]; then
    review_execution_failure 'The profile must resolve to a file inside the base checkout.'
    return 2
  fi
  if [[ "$(git -C "$base" rev-parse HEAD)" != "$KW_BASE_SHA" ||
        "$(git -C "$head" rev-parse HEAD)" != "$KW_HEAD_SHA" ]]; then
    review_execution_failure 'The review checkout SHAs do not match the pull request.'
    return 2
  fi

  if [[ -n "${KW_GITHUB_REPOSITORY:-}" || -n "${KW_GITHUB_PR:-}" ||
        -n "${KW_GITHUB_RUN_ID:-}" || -n "${KW_GITHUB_RUN_ATTEMPT:-}" ]]; then
    provenance=(--github-repository "${KW_GITHUB_REPOSITORY:-}" --github-pr "${KW_GITHUB_PR:-}"
      --github-run-id "${KW_GITHUB_RUN_ID:-}" --github-run-attempt "${KW_GITHUB_RUN_ATTEMPT:-}")
    if [[ -v KW_CHECK_RUN_ID ]]; then
      provenance+=(--github-check-run-id "$KW_CHECK_RUN_ID")
    fi
  fi
  result=0
  "$KW_BINARY" review run --ci-exit-codes --profile "$profile" --before-root "$base" --after-root "$head" \
    --before-ref "$KW_BASE_SHA" --after-ref "$KW_HEAD_SHA" --output "$KW_OUTPUT" "${provenance[@]}" || result=$?
  case "$result" in
    0|1) ;;
    3) review_execution_failure 'Kubewiser could not read or validate the review inputs.'; return 2 ;;
    4) review_execution_failure 'Kubewiser could not create the review bundle.'; return 2 ;;
    124) review_execution_failure 'Kubewiser reached its review deadline.'; return 2 ;;
    130) review_execution_failure 'The review process was canceled.'; return 2 ;;
    *) review_execution_failure 'Kubewiser could not complete the review.'; return 2 ;;
  esac
  if ! "$KW_BINARY" review verify --bundle "$KW_OUTPUT" >/dev/null; then
    review_execution_failure 'The saved review bundle failed verification.'
    return 2
  fi
  {
    cat -- "$KW_OUTPUT/summary.md"
    if [[ -n "$artifact_name" ]]; then
      printf '\nArtifact name: `%s`\n' "$artifact_name"
    fi
    printf '\n%s\n' 'The workflow requests 14 days of artifact retention. If the upload was interrupted or the bundle expired, look for a verified team archive for the recorded run and attempt. Rerun the workflow if the original attempt is eligible and the PR revisions still match. Use a new review if either revision changed.'
  } >> "$GITHUB_STEP_SUMMARY"
  {
    printf 'review_code=%s\n' "$result"
    if [[ -n "$artifact_name" ]]; then
      printf 'artifact_name=%s\n' "$artifact_name"
    fi
  } >> "$GITHUB_OUTPUT"
}

conclude() {
  case "$KW_MODE:$KW_REVIEW_CODE" in
    observe:0|observe:1|block:0) return 0 ;;
    block:1) echo 'Kubewiser blocked this change. See the review bundle.' >&2; return 1 ;;
    *) echo 'Invalid review mode or missing review result.' >&2; return 2 ;;
  esac
}

finalize() {
  freshness && conclude
}

case "${1:-}" in
  freshness) freshness ;;
  finalize) finalize ;;
  checkout-failure) checkout_failure "${2:-}" "${3:-}" ;;
  evaluate) evaluate ;;
  artifact-link) artifact_link ;;
  artifact-failure) artifact_failure ;;
  conclude) conclude ;;
  *) echo 'Expected freshness, finalize, checkout-failure, evaluate, artifact-link, artifact-failure or conclude.' >&2; exit 2 ;;
esac
