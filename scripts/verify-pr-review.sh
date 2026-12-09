#!/usr/bin/env bash
set -euo pipefail

if [[ "$#" != 1 ]]; then
  echo 'Usage: bash scripts/verify-pr-review.sh KUBEWISER_BINARY' >&2
  exit 2
fi

export KW_BINARY
KW_BINARY="$(realpath -e -- "$1")"
repo="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
fixtures="$repo/docs/examples/network-migration"
runner="$repo/scripts/run-review-pilot.sh"
temp="$(realpath -e -- "${TMPDIR:-/tmp}")"
scratch="$(mktemp -d "$temp/kubewiser-pr-review.XXXXXXXX")"
cleanup() {
  local resolved
  resolved="$(realpath -e -- "$scratch")" || return 0
  if [[ "$resolved" == "$temp"/kubewiser-pr-review.* && "$resolved" == "$scratch" ]]; then
    rm -rf -- "$resolved"
  fi
}
trap cleanup EXIT

export KW_BASE_ROOT="$scratch/base"
export KW_HEAD_ROOT="$scratch/head"
export KW_PROFILE=docs/examples/network-migration/review-profile.json
export GITHUB_OUTPUT="$scratch/github-output"
export GITHUB_STEP_SUMMARY="$scratch/github-summary.md"
export KW_BASE_SHA KW_HEAD_SHA KW_OUTPUT
base_files="$KW_BASE_ROOT/docs/examples/network-migration"
head_files="$KW_HEAD_ROOT/docs/examples/network-migration"

mkdir -p -- "$base_files"
git init -q "$KW_BASE_ROOT"
git -C "$KW_BASE_ROOT" config core.autocrlf false
cp -- "$fixtures"/{before.yaml,before.jsonl,ci-gate.json,review-profile.json} "$base_files/"
cp -- "$fixtures/before.yaml" "$base_files/after.yaml"

commit_all() {
  git -C "$1" add -- .
  git -C "$1" -c user.name='Kubewiser fixture' -c user.email='fixture@example.invalid' \
    -c commit.gpgsign=false -c core.hooksPath=/dev/null commit -qm "$2"
}

expect_exit() {
  local expected="$1" result=0
  shift
  "$@" || result=$?
  if [[ "$result" != "$expected" ]]; then
    printf 'Expected exit %s, got %s: %s\n' "$expected" "$result" "$*" >&2
    exit 1
  fi
}

commit_all "$KW_BASE_ROOT" 'Passing baseline'
git -c core.autocrlf=false clone -q "$KW_BASE_ROOT" "$KW_HEAD_ROOT"
git -C "$KW_HEAD_ROOT" config core.autocrlf false
KW_BASE_SHA="$(git -C "$KW_BASE_ROOT" rev-parse HEAD)"
printf '\n# Kubewiser pilot pass candidate\n' >>"$head_files/after.yaml"
commit_all "$KW_HEAD_ROOT" 'Passing candidate with unchanged workload objects'
KW_HEAD_SHA="$(git -C "$KW_HEAD_ROOT" rev-parse HEAD)"
test "$KW_BASE_SHA" != "$KW_HEAD_SHA"
KW_OUTPUT="$scratch/pass"
bash "$runner" evaluate >/dev/null
grep -qx 'review_code=0' "$GITHUB_OUTPUT"
KW_MODE=block KW_REVIEW_CODE=0 expect_exit 0 bash "$runner" conclude
KW_MODE=observe KW_REVIEW_CODE=0 expect_exit 0 bash "$runner" conclude
pass_metadata="$("$KW_BINARY" review verify --bundle "$KW_OUTPUT")"
grep -Fq "\"before_ref\": \"$KW_BASE_SHA\"" <<< "$pass_metadata"
grep -Fq "\"after_ref\": \"$KW_HEAD_SHA\"" <<< "$pass_metadata"

cp -- "$fixtures/after.yaml" "$head_files/after.yaml"
printf 'This candidate policy is deliberately invalid.\n' >"$head_files/ci-gate.json"
printf 'This candidate profile is deliberately invalid.\n' >"$head_files/review-profile.json"
commit_all "$KW_HEAD_ROOT" 'Blocked candidate with ignored candidate policy and profile'
KW_HEAD_SHA="$(git -C "$KW_HEAD_ROOT" rev-parse HEAD)"

# Reproduce the SHA-only, shallow checkout using a base remote whose
# advertised branch does not contain the fork commit.
pr_origin="$scratch/pr-origin.git"
git init -q --bare "$pr_origin"
git -C "$pr_origin" fetch -q --no-tags "$KW_BASE_ROOT" HEAD:refs/heads/main
git -C "$pr_origin" fetch -q --no-tags "$KW_HEAD_ROOT" HEAD:refs/pull/17/head
test "$(git -C "$pr_origin" rev-parse refs/heads/main)" = "$KW_BASE_SHA"
test "$(git -C "$pr_origin" rev-parse refs/pull/17/head)" = "$KW_HEAD_SHA"
expect_exit 1 git -C "$pr_origin" merge-base --is-ancestor "$KW_HEAD_SHA" refs/heads/main
merge_sha="$(git -C "$pr_origin" -c user.name='Kubewiser fixture' -c user.email='fixture@example.invalid' \
  -c commit.gpgsign=false commit-tree "$KW_HEAD_SHA^{tree}" -p "$KW_BASE_SHA" -p "$KW_HEAD_SHA" -m 'Synthetic PR merge')"
git -C "$pr_origin" update-ref refs/pull/17/merge "$merge_sha"

checkout_pinned_pr_commit() {
  local dir="$1" sha="$2"
  git init -q "$dir"
  git -C "$dir" config core.autocrlf false
  git -C "$dir" remote add origin "$pr_origin"
  git -C "$dir" -c protocol.version=2 fetch -q --no-tags --prune --no-recurse-submodules --depth=1 origin "$sha"
  git -C "$dir" checkout -q --detach "$sha"
  test "$(git -C "$dir" rev-parse HEAD)" = "$sha"
  test "$(git -C "$dir" rev-parse --is-shallow-repository)" = true
}
fork_checkout="$scratch/fork-checkout"
merge_checkout="$scratch/merge-checkout"
checkout_pinned_pr_commit "$fork_checkout" "$KW_HEAD_SHA"
checkout_pinned_pr_commit "$merge_checkout" "$merge_sha"
cmp -s "$fork_checkout/docs/examples/network-migration/after.yaml" \
  "$merge_checkout/docs/examples/network-migration/after.yaml"
KW_HEAD_ROOT="$merge_checkout" KW_OUTPUT="$scratch/rejected-merge" \
  GITHUB_STEP_SUMMARY="$scratch/merge-revision.md" GITHUB_OUTPUT="$scratch/merge-outputs" \
  expect_exit 2 bash "$runner" evaluate
grep -Fq 'The review checkout SHAs do not match the pull request.' "$scratch/merge-revision.md"
test ! -e "$scratch/rejected-merge"
test ! -e "$scratch/merge-outputs"

KW_OUTPUT="$scratch/blocked"
export KW_GITHUB_REPOSITORY=example/kubewiser-fixture KW_GITHUB_PR=17
export KW_GITHUB_RUN_ID=442 KW_GITHUB_RUN_ATTEMPT=1
KW_HEAD_ROOT="$fork_checkout" KW_CHECK_RUN_ID=51001 bash "$runner" evaluate >/dev/null
grep -qx 'review_code=1' "$GITHUB_OUTPUT"
grep -qx 'artifact_name=kubewiser-network-review-attempt-1-check-51001' "$GITHUB_OUTPUT"
expected_outputs="$(cat -- "$GITHUB_OUTPUT")"
grep -Fxq 'Artifact name: `kubewiser-network-review-attempt-1-check-51001`' "$GITHUB_STEP_SUMMARY"
grep -Fxq 'GitHub check run ID: `51001`' "$GITHUB_STEP_SUMMARY"
grep -Fq '"check_run_id": 51001' "$KW_OUTPUT/review.json"
grep -Fq 'Candidate | failed | 1 | 1' "$GITHUB_STEP_SUMMARY"
grep -Fq 'https://github.com/example/kubewiser-fixture/actions/runs/442/attempts/1' "$GITHUB_STEP_SUMMARY"
grep -Fq '"schema_version": "v2"' "$KW_OUTPUT/review.json"
grep -Fq "Base: \`$KW_BASE_SHA\` · Head: \`$KW_HEAD_SHA\`" "$GITHUB_STEP_SUMMARY"
checksum=(sha256sum)
if ! command -v sha256sum >/dev/null; then checksum=(shasum -a 256); fi
for input in profile gate; do
  case "$input" in
    profile) file=review-profile.json ;;
    gate) file=ci-gate.json ;;
  esac
  base_hash="$("${checksum[@]}" -- "$base_files/$file")"
  head_hash="$("${checksum[@]}" -- "$head_files/$file")"
  grep -Fq "| \`$input\` | \`${base_hash%% *}\` |" "$GITHUB_STEP_SUMMARY"
  if grep -Fq "${head_hash%% *}" "$GITHUB_STEP_SUMMARY"; then
    echo "The review summary used the candidate's $input digest." >&2
    exit 1
  fi
done
grep -Fxq '| 2 | `target_policy_block` | `review_target_network_policy` | `/Pod/demo/demo-app` · `after.manifest:9` | `demo/isolate-api` |' "$GITHUB_STEP_SUMMARY"
for lang in en ko; do
  grep -Fq 'href="#review-row-2"' "$KW_OUTPUT/review.$lang.html"
  grep -Fq 'id="review-row-2" tabindex="-1"' "$KW_OUTPUT/review.$lang.html"
done
grep -Fq 'The workflow requests 14 days of artifact retention' "$GITHUB_STEP_SUMMARY"
ruleset="$(sed -nE 's/^Network review ruleset: `([^`]+)`$/\1/p' "$KW_OUTPUT/summary.md")"
[[ "$ruleset" =~ ^network-review/v[1-9][0-9]*$ ]]
grep -Fxq "Network review ruleset: \`$ruleset\`" "$GITHUB_STEP_SUMMARY"
for report in baseline.json candidate.json; do
  grep -Fq "\"analysis_ruleset\": \"$ruleset\"" "$KW_OUTPUT/$report"
done
archive="$scratch/downloaded-review.zip"
"$KW_BINARY" review pack --bundle "$KW_OUTPUT" --output "$archive" >/dev/null
artifact_digest="$("${checksum[@]}" -- "$archive")"
artifact_digest="${artifact_digest%% *}"
engine_commit="$(sed -nE 's/^  "tool_commit": "([0-9a-f]{40})",$/\1/p' "$KW_OUTPUT/review.json")"
artifact_url=https://github.com/example/kubewiser-fixture/actions/runs/442/artifacts/22
KW_ARTIFACT_URL="$artifact_url" KW_TOOL_COMMIT="$engine_commit" KW_CHECK_RUN_ID=51001 \
  KW_ARTIFACT_DIGEST="sha256:$artifact_digest" bash "$runner" artifact-link
grep -Fq "GitHub artifact SHA-256 \`$artifact_digest\`" "$GITHUB_STEP_SUMMARY"
grep -Fq "[kubewiser-network-review]($artifact_url)" "$GITHUB_STEP_SUMMARY"
sed -n '/^```json$/,/^```$/{ /^```/d; p; }' "$GITHUB_STEP_SUMMARY" >"$scratch/expected-review.json"
grep -Fq '"schema_version": "v2"' "$scratch/expected-review.json"
grep -Fq '"check_run_id": 51001' "$scratch/expected-review.json"
"$KW_BINARY" review verify --archive "$archive" --expect "$scratch/expected-review.json" >/dev/null
if [[ -n "$engine_commit" ]]; then
  grep -Fq "\"tool_commit\": \"$engine_commit\"" "$scratch/expected-review.json"
fi

# A different job in the same run and attempt keeps a separate, verifiable ZIP.
other_check="$scratch/other-check"
other_summary="$scratch/other-check.md"
other_archive="$scratch/other-check.zip"
KW_CHECK_RUN_ID=51002 KW_OUTPUT="$other_check" GITHUB_STEP_SUMMARY="$other_summary" \
  GITHUB_OUTPUT="$scratch/other-check-outputs" bash "$runner" evaluate >/dev/null
grep -qx 'review_code=1' "$scratch/other-check-outputs"
grep -qx 'artifact_name=kubewiser-network-review-attempt-1-check-51002' "$scratch/other-check-outputs"
grep -Fxq 'Artifact name: `kubewiser-network-review-attempt-1-check-51002`' "$other_summary"
grep -Fxq "$(grep "^Input set SHA-256:" "$GITHUB_STEP_SUMMARY")" "$other_summary"
"$KW_BINARY" review pack --bundle "$other_check" --output "$other_archive" >/dev/null
other_digest="$("${checksum[@]}" -- "$other_archive")"
other_digest="${other_digest%% *}"
test "$other_digest" != "$artifact_digest"
other_url=https://github.com/example/kubewiser-fixture/actions/runs/442/artifacts/23
GITHUB_STEP_SUMMARY="$other_summary" KW_ARTIFACT_URL="$other_url" KW_ARTIFACT_DIGEST="$other_digest" \
  KW_TOOL_COMMIT="$engine_commit" KW_CHECK_RUN_ID=51002 bash "$runner" artifact-link
grep -Fq "[kubewiser-network-review]($other_url)" "$other_summary"
sed -n '/^```json$/,/^```$/{ /^```/d; p; }' "$other_summary" >"$scratch/other-check.json"
grep -Fq '"check_run_id": 51002' "$scratch/other-check.json"
"$KW_BINARY" review verify --archive "$other_archive" --expect "$scratch/other-check.json" >/dev/null
cat >"$scratch/paired-observation-plan.json" <<'JSON'
{
  "schema_version": "v1", "project": "demo-app", "repository": "example/kubewiser-fixture",
  "starts_at": "2000-01-01T00:00:00Z", "ends_at": "2200-01-01T00:00:00Z",
  "cases": [
    {"id": "observe", "expected": "blocked", "pull_request": 17, "mode": "observe"},
    {"id": "block", "expected": "blocked", "pull_request": 17, "mode": "block"}
  ]
}
JSON
cat >"$scratch/paired-observation-results.json" <<'JSON'
{
  "schema_version": "v1",
  "cases": [
    {"id": "observe", "bundle": "downloaded-review.zip", "archive_expectation": "expected-review.json",
     "check": {"mode": "observe", "conclusion": "success"}},
    {"id": "block", "bundle": "other-check.zip", "archive_expectation": "other-check.json",
     "check": {"mode": "block", "conclusion": "failure"}}
  ]
}
JSON
"$KW_BINARY" review observe --plan "$scratch/paired-observation-plan.json" \
  --results "$scratch/paired-observation-results.json" >"$scratch/paired-observation.json"
grep -Fxq '  "blocked": 2,' "$scratch/paired-observation.json"
grep -Fq '"check_run_id": 51001' "$scratch/paired-observation.json"
grep -Fq '"check_run_id": 51002' "$scratch/paired-observation.json"
test "$(grep -Fc '"check_expectation": "matched"' "$scratch/paired-observation.json")" -eq 2
grep -Fq '"expected_check_conclusion": "success"' "$scratch/paired-observation.json"
grep -Fq '"expected_check_conclusion": "failure"' "$scratch/paired-observation.json"
if grep -Fq '"check_gate_mismatch": true' "$scratch/paired-observation.json"; then
  echo 'A correct check conclusion disagreed with the recorded gate.' >&2
  exit 1
fi
for pair in first second; do
  wrong_zip="$archive"
  wrong_expectation="$scratch/other-check.json"
  if [[ "$pair" == second ]]; then
    wrong_zip="$other_archive"
    wrong_expectation="$scratch/expected-review.json"
  fi
  expect_exit 2 "$KW_BINARY" review verify --archive "$wrong_zip" --expect "$wrong_expectation" \
    >"$scratch/wrong-check-output" 2>"$scratch/wrong-check-error"
  test ! -s "$scratch/wrong-check-output"
  grep -Fq 'ZIP SHA-256 differs' "$scratch/wrong-check-error"
done

# Keep the ZIP and its digest intact while copying the other check ID.
sed 's/"check_run_id": 51001/"check_run_id": 51002/' "$scratch/expected-review.json" >"$scratch/misidentified-check.json"
expect_exit 2 "$KW_BINARY" review verify --archive "$archive" --expect "$scratch/misidentified-check.json" \
  >"$scratch/misidentified-check-output" 2>"$scratch/misidentified-check-error"
test ! -s "$scratch/misidentified-check-output"
grep -Fq 'ZIP check_run_id differs from the expected check run' "$scratch/misidentified-check-error"
imported="$scratch/imported-review"
expect_exit 2 "$KW_BINARY" review unpack --archive "$archive" --expect "$scratch/misidentified-check.json" \
  --output "$imported" >"$scratch/rejected-unpack-output" 2>"$scratch/rejected-unpack-error"
test ! -e "$imported"
test ! -s "$scratch/rejected-unpack-output"
grep -Fq 'ZIP check_run_id differs from the expected check run' "$scratch/rejected-unpack-error"
"$KW_BINARY" review unpack --archive "$archive" --expect "$scratch/expected-review.json" --output "$imported" \
  >"$scratch/imported-review.json"
cmp -s "$KW_OUTPUT/review.json" "$scratch/imported-review.json"
for report in review.ko.html review.en.html; do
  cmp -s "$KW_OUTPUT/$report" "$imported/$report"
done

# A missing runner identity cannot lead to an upload with an empty name.
for bad_check in "" 0 bad-check; do
  KW_CHECK_RUN_ID="$bad_check" KW_OUTPUT="$scratch/invalid-check" \
    GITHUB_STEP_SUMMARY="$scratch/invalid-check.md" GITHUB_OUTPUT="$scratch/invalid-check-outputs" \
    expect_exit 2 bash "$runner" evaluate
done
KW_CHECK_RUN_ID=51001 KW_GITHUB_RUN_ATTEMPT=0 KW_OUTPUT="$scratch/invalid-check" \
  GITHUB_STEP_SUMMARY="$scratch/invalid-check.md" GITHUB_OUTPUT="$scratch/invalid-check-outputs" \
  expect_exit 2 bash "$runner" evaluate
test ! -e "$scratch/invalid-check"
test ! -e "$scratch/invalid-check-outputs"
grep -Fq 'did not provide a valid check run ID and attempt' "$scratch/invalid-check.md"

KW_ARTIFACT_URL="$artifact_url" KW_ARTIFACT_DIGEST="$artifact_digest" KW_GITHUB_RUN_ATTEMPT=2 \
  GITHUB_STEP_SUMMARY="$scratch/other-attempt.md" bash "$runner" artifact-link
sed -n '/^```json$/,/^```$/{ /^```/d; p; }' "$scratch/other-attempt.md" >"$scratch/other-attempt.json"
expect_exit 2 "$KW_BINARY" review verify --archive "$archive" --expect "$scratch/other-attempt.json" \
  >"$scratch/other-attempt-output" 2>"$scratch/other-attempt-error"
test ! -s "$scratch/other-attempt-output"
grep -Fq 'run or attempt differs' "$scratch/other-attempt-error"

KW_ARTIFACT_URL="$artifact_url" KW_ARTIFACT_DIGEST=invalid \
  GITHUB_STEP_SUMMARY="$scratch/no-digest.md" bash "$runner" artifact-link
KW_ARTIFACT_URL="$artifact_url" KW_ARTIFACT_DIGEST="$artifact_digest" KW_GITHUB_RUN_ATTEMPT= \
  GITHUB_STEP_SUMMARY="$scratch/no-attempt.md" bash "$runner" artifact-link
for summary in "$scratch/no-digest.md" "$scratch/no-attempt.md"; do
  grep -Fq "[kubewiser-network-review]($artifact_url)" "$summary"
  if grep -Fq 'expected-review.json' "$summary"; then
    echo 'The summary advertised verification JSON without a complete artifact identity.' >&2
    exit 1
  fi
done
first_meta_hash="$("${checksum[@]}" -- "$KW_OUTPUT/review.json")"
for code in 0 1; do
  summary="$scratch/upload-failure-$code.md"
  verdict=passed
  if [[ "$code" == 1 ]]; then verdict=blocked; fi
  KW_REVIEW_CODE="$code" GITHUB_STEP_SUMMARY="$summary" bash "$runner" artifact-failure >/dev/null
  grep -Fq "The review completed with gate status **$verdict**." "$summary"
  grep -Fq 'This check failed during artifact transfer.' "$summary"
  grep -Fq 'Rerun eligible jobs if the base and candidate revisions still match.' "$summary"
  if grep -Fq '/artifacts/' "$summary"; then
    echo "An upload failure advertised an artifact download." >&2
    exit 1
  fi
done
KW_REVIEW_CODE=2 GITHUB_STEP_SUMMARY="$scratch/no-upload-failure.md" expect_exit 2 bash "$runner" artifact-failure
test ! -e "$scratch/no-upload-failure.md"

# Retry the same PR inputs in a new attempt without touching the first bundle.
KW_GITHUB_RUN_ATTEMPT=2 KW_CHECK_RUN_ID=51003 GITHUB_STEP_SUMMARY="$scratch/retry.md" \
  GITHUB_OUTPUT="$scratch/retry-outputs" KW_OUTPUT="$scratch/retry" bash "$runner" evaluate >/dev/null
grep -qx 'review_code=1' "$scratch/retry-outputs"
grep -qx 'artifact_name=kubewiser-network-review-attempt-2-check-51003' "$scratch/retry-outputs"
grep -Fq '/actions/runs/442/attempts/2' "$scratch/retry.md"
input_hash_line="$(grep '^Input set SHA-256:' "$GITHUB_STEP_SUMMARY")"
grep -Fxq "$input_hash_line" "$scratch/retry.md"
test "$("${checksum[@]}" -- "$KW_OUTPUT/review.json")" = "$first_meta_hash"
"$KW_BINARY" review verify --bundle "$scratch/retry" >/dev/null
for invalid_link in invalid \
  https://github.com/example/kubewiser-fixture/actions/runs/441/artifacts/22 \
  https://github.com/example/other/actions/runs/442/artifacts/22; do
  GITHUB_STEP_SUMMARY="$scratch/no-link.md" KW_ARTIFACT_URL="$invalid_link" bash "$runner" artifact-link
  test ! -e "$scratch/no-link.md"
done
for side in base candidate; do
  sha="$KW_HEAD_SHA"
  if [[ "$side" == base ]]; then
    sha="$KW_BASE_SHA"
  fi
  GITHUB_STEP_SUMMARY="$scratch/$side-checkout.md" bash "$runner" checkout-failure "$side" "$sha" >/dev/null
  grep -Fq "Could not check out the $side commit \`$sha\`." "$scratch/$side-checkout.md"
  grep -Fq 'Rerun the workflow if the PR still has the same base and candidate revisions' "$scratch/$side-checkout.md"
done
expect_exit 2 bash "$runner" checkout-failure base invalid
KW_MODE=block KW_REVIEW_CODE=1 expect_exit 1 bash "$runner" conclude
KW_MODE=unknown KW_REVIEW_CODE=1 expect_exit 2 bash "$runner" conclude
"$KW_BINARY" review verify --bundle "$KW_OUTPUT" >/dev/null

# A fresh observation run keeps the blocked policy verdict and allows the check.
KW_MODE=observe KW_GITHUB_RUN_ID=443 GITHUB_STEP_SUMMARY="$scratch/recovery.md" \
  GITHUB_OUTPUT="$scratch/recovery-outputs" KW_OUTPUT="$scratch/recovery" bash "$runner" evaluate >/dev/null
grep -qx 'review_code=1' "$scratch/recovery-outputs"
grep -Fq 'Candidate | failed | 1 | 1' "$scratch/recovery.md"
grep -Fq '/actions/runs/443/attempts/1' "$scratch/recovery.md"
grep -Fxq "$input_hash_line" "$scratch/recovery.md"
KW_MODE=observe KW_REVIEW_CODE=1 expect_exit 0 bash "$runner" conclude
"$KW_BINARY" review verify --bundle "$scratch/recovery" >/dev/null
test "$("${checksum[@]}" -- "$KW_OUTPUT/review.json")" = "$first_meta_hash"

# The CLI is stubbed at the API boundary so these cases never contact GitHub.
export KW_BASE_BRANCH=main
export KW_FIXTURE_PR="$scratch/pull-response"
mkdir -- "$scratch/bin"
cat >"$scratch/bin/gh" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail
[[ "$#" == 6 && "$1" == api && "$2" == --hostname && "$3" == github.com &&
   "$4" == repos/example/kubewiser-fixture/pulls/17 && "$5" == --jq &&
   "$6" == '[.state, .base.ref, .base.sha, .head.sha] | .[]' ]]
cat -- "$KW_FIXTURE_PR"
BASH
chmod +x "$scratch/bin/gh"
export PATH="$scratch/bin:$PATH"
printf '%s\n' open main "$KW_BASE_SHA" "$KW_HEAD_SHA" >"$KW_FIXTURE_PR"
bash "$runner" freshness

for mode in observe block; do
  expected=0
  url="$artifact_url"
  digest="$artifact_digest"
  check_run=51001
  if [[ "$mode" == block ]]; then
    expected=1
    url="$other_url"
    digest="$other_digest"
    check_run=51002
  fi
  summary="$scratch/final-$mode.md"
  GITHUB_STEP_SUMMARY="$summary" KW_ARTIFACT_URL="$url" KW_ARTIFACT_DIGEST="$digest" KW_TOOL_COMMIT="$engine_commit" \
    KW_CHECK_RUN_ID="$check_run" bash "$runner" artifact-link
  GITHUB_STEP_SUMMARY="$summary" KW_MODE="$mode" KW_REVIEW_CODE=1 \
    expect_exit "$expected" bash "$runner" finalize
  grep -Fq '### Download the bundle for the recorded revisions' "$summary"
  grep -Fq 'save the ZIP and its verification JSON before re-running all jobs' "$summary"
  grep -Fq "$url" "$summary"
  grep -Fq "$digest" "$summary"
  grep -Fq "\"check_run_id\": $check_run" "$summary"
done

stale_summary="$scratch/final-stale.md"
GITHUB_STEP_SUMMARY="$stale_summary" KW_ARTIFACT_URL="$artifact_url" KW_ARTIFACT_DIGEST="$artifact_digest" \
  KW_TOOL_COMMIT="$engine_commit" KW_CHECK_RUN_ID=51001 bash "$runner" artifact-link
printf '%s\n' open main "$KW_BASE_SHA" "$KW_BASE_SHA" >"$KW_FIXTURE_PR"
GITHUB_STEP_SUMMARY="$stale_summary" KW_MODE=observe KW_REVIEW_CODE=1 \
  expect_exit 2 bash "$runner" finalize
grep -Fq '## Kubewiser PR revision check failed' "$stale_summary"
grep -Fq 'The candidate commit changed.' "$stale_summary"
grep -Fq '### Download the bundle for the recorded revisions' "$stale_summary"
grep -Fq 'Check the PR revision result before using it for the current change.' "$stale_summary"
grep -Fq "$artifact_url" "$stale_summary"
sed -n '/^```json$/,/^```$/{ /^```/d; p; }' "$stale_summary" >"$scratch/stale-expected-review.json"
"$KW_BINARY" review verify --archive "$archive" --expect "$scratch/stale-expected-review.json" >/dev/null
before_finalize="$scratch/receipt-before-finalize.md"
GITHUB_STEP_SUMMARY="$before_finalize" KW_ARTIFACT_URL="$artifact_url" KW_ARTIFACT_DIGEST="$artifact_digest" \
  KW_TOOL_COMMIT="$engine_commit" KW_CHECK_RUN_ID=51001 bash "$runner" artifact-link
sed -n '/^```json$/,/^```$/{ /^```/d; p; }' "$before_finalize" >"$scratch/receipt-expected-review.json"
cmp "$scratch/stale-expected-review.json" "$scratch/receipt-expected-review.json"
"$KW_BINARY" review verify --archive "$archive" --expect "$scratch/receipt-expected-review.json" >/dev/null
printf '%s\n' open main "$KW_BASE_SHA" "$KW_HEAD_SHA" >"$KW_FIXTURE_PR"

KW_HEAD_SHA="$KW_BASE_SHA" expect_exit 2 bash "$runner" freshness
KW_BASE_SHA="$KW_HEAD_SHA" expect_exit 2 bash "$runner" freshness
KW_BASE_BRANCH=release expect_exit 2 bash "$runner" freshness
printf '%s\n' closed main "$KW_BASE_SHA" "$KW_HEAD_SHA" >"$KW_FIXTURE_PR"
expect_exit 2 bash "$runner" freshness
printf '%s\n' open main null "$KW_HEAD_SHA" >"$KW_FIXTURE_PR"
expect_exit 2 bash "$runner" freshness
rm -- "$KW_FIXTURE_PR"
expect_exit 2 bash "$runner" freshness

KW_OUTPUT="$scratch/invalid"
KW_HEAD_SHA="$KW_BASE_SHA" expect_exit 2 bash "$runner" evaluate
cp -- "$fixtures/review-profile.json" "$scratch/outside.json"
KW_PROFILE=../outside.json expect_exit 2 bash "$runner" evaluate
KW_BASE_ROOT="$scratch/missing" expect_exit 2 bash "$runner" evaluate
for invalid_input in missing malformed; do
  if [[ "$invalid_input" == missing ]]; then
    rm -- "$head_files/after.yaml"
  else
    printf 'bad manifest: [\n' >"$head_files/after.yaml"
  fi
  commit_all "$KW_HEAD_ROOT" "$invalid_input candidate input"
  KW_HEAD_SHA="$(git -C "$KW_HEAD_ROOT" rev-parse HEAD)"
  for mode in observe block; do
    summary="$scratch/$invalid_input-input-$mode.md"
    GITHUB_STEP_SUMMARY="$summary" KW_MODE="$mode" expect_exit 2 bash "$runner" evaluate
    grep -Fq 'Kubewiser could not read or validate the review inputs.' "$summary"
    test ! -e "$KW_OUTPUT"
    test "$(cat -- "$GITHUB_OUTPUT")" = "$expected_outputs"
  done
done

cp -- "$fixtures/after.yaml" "$head_files/after.yaml"
commit_all "$KW_HEAD_ROOT" 'Restore the blocked candidate manifests'
KW_HEAD_SHA="$(git -C "$KW_HEAD_ROOT" rev-parse HEAD)"

mkdir -- "$scratch/existing-output"
GITHUB_STEP_SUMMARY="$scratch/bundle-creation-failure.md" KW_OUTPUT="$scratch/existing-output" \
  expect_exit 2 bash "$runner" evaluate
grep -Fq 'Kubewiser could not create the review bundle.' "$scratch/bundle-creation-failure.md"
test ! -e "$scratch/existing-output/review.json"
test "$(cat -- "$GITHUB_OUTPUT")" = "$expected_outputs"

cat >"$scratch/bin/review-verification-error" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$1:$2" == review:verify ]]; then
  echo 'Injected bundle integrity failure.' >&2
  exit 2
fi
exec "$KW_FIXTURE_BINARY" "$@"
BASH
chmod +x "$scratch/bin/review-verification-error"
KW_FIXTURE_BINARY="$KW_BINARY" KW_BINARY="$scratch/bin/review-verification-error" \
  GITHUB_STEP_SUMMARY="$scratch/bundle-verification-failure.md" KW_OUTPUT="$scratch/unverified-bundle" \
  expect_exit 2 bash "$runner" evaluate
grep -Fq 'The saved review bundle failed verification.' "$scratch/bundle-verification-failure.md"
test "$(cat -- "$GITHUB_OUTPUT")" = "$expected_outputs"

KW_OUTPUT="$scratch/prior-base"
GITHUB_STEP_SUMMARY="$scratch/prior-base.md" bash "$runner" evaluate >/dev/null

sed '/"fail_on"/s/\[.*\]/["target_observed_drop"]/' "$fixtures/ci-gate.json" >"$base_files/ci-gate.json"
commit_all "$KW_BASE_ROOT" 'Update the trusted base policy'
KW_BASE_SHA="$(git -C "$KW_BASE_ROOT" rev-parse HEAD)"
KW_OUTPUT="$scratch/updated-base"
GITHUB_STEP_SUMMARY="$scratch/updated-base.md" bash "$runner" evaluate >/dev/null
tail -n 1 "$GITHUB_OUTPUT" | grep -qx 'review_code=0'
updated_gate_hash="$("${checksum[@]}" -- "$base_files/ci-gate.json")"
grep -Fq "| \`gate\` | \`${updated_gate_hash%% *}\` |" "$scratch/updated-base.md"
grep -Fq "Base: \`$KW_BASE_SHA\` · Head: \`$KW_HEAD_SHA\`" "$scratch/updated-base.md"
"$KW_BINARY" review verify --bundle "$KW_OUTPUT" >/dev/null

mkdir -- "$scratch/revision-history"
cp -R -- "$scratch/prior-base" "$KW_OUTPUT" "$scratch/revision-history/"
"$KW_BINARY" review list --root "$scratch/revision-history" --repository "$KW_GITHUB_REPOSITORY" --pr "$KW_GITHUB_PR" \
  --current-head "$KW_HEAD_SHA" --current-base "$KW_BASE_SHA" >"$scratch/revision-history.json"
grep -Fq '"revision_status": "current"' "$scratch/revision-history.json"
grep -Fq '"revision_status": "other_base"' "$scratch/revision-history.json"
printf 'Verified passing and blocked bundles, observe and block modes, fixed SHAs, current PR revisions, fork head checkout, distinct check artifacts, artifact recovery, trusted policy, and execution errors.\n'
