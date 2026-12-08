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
KW_HEAD_SHA="$KW_BASE_SHA"
KW_OUTPUT="$scratch/pass"
bash "$runner" evaluate >/dev/null
grep -qx 'review_code=0' "$GITHUB_OUTPUT"
KW_MODE=block KW_REVIEW_CODE=0 expect_exit 0 bash "$runner" conclude
"$KW_BINARY" review verify --bundle "$KW_OUTPUT" >/dev/null

cp -- "$fixtures/after.yaml" "$head_files/after.yaml"
printf 'This candidate policy is deliberately invalid.\n' >"$head_files/ci-gate.json"
commit_all "$KW_HEAD_ROOT" 'Blocked candidate with an ignored candidate policy'
KW_HEAD_SHA="$(git -C "$KW_HEAD_ROOT" rev-parse HEAD)"
KW_OUTPUT="$scratch/blocked"
export KW_GITHUB_REPOSITORY=example/kubewiser-fixture KW_GITHUB_PR=17
export KW_GITHUB_RUN_ID=442 KW_GITHUB_RUN_ATTEMPT=1
bash "$runner" evaluate >/dev/null
grep -qx 'review_code=1' "$GITHUB_OUTPUT"
grep -Fq 'Candidate | failed | 1 | 1' "$GITHUB_STEP_SUMMARY"
grep -Fq 'https://github.com/example/kubewiser-fixture/actions/runs/442/attempts/1' "$GITHUB_STEP_SUMMARY"
grep -Fq '"schema_version": "v2"' "$KW_OUTPUT/review.json"
KW_MODE=observe KW_REVIEW_CODE=1 expect_exit 0 bash "$runner" conclude
KW_MODE=block KW_REVIEW_CODE=1 expect_exit 1 bash "$runner" conclude
KW_MODE=unknown KW_REVIEW_CODE=1 expect_exit 2 bash "$runner" conclude
"$KW_BINARY" review verify --bundle "$KW_OUTPUT" >/dev/null

KW_OUTPUT="$scratch/invalid"
KW_HEAD_SHA="$KW_BASE_SHA" expect_exit 2 bash "$runner" evaluate
cp -- "$fixtures/review-profile.json" "$scratch/outside.json"
KW_PROFILE=../outside.json expect_exit 2 bash "$runner" evaluate
KW_BASE_ROOT="$scratch/missing" expect_exit 2 bash "$runner" evaluate
printf 'bad manifest: [\n' >"$head_files/after.yaml"
commit_all "$KW_HEAD_ROOT" 'Malformed candidate input'
KW_HEAD_SHA="$(git -C "$KW_HEAD_ROOT" rev-parse HEAD)"
expect_exit 2 bash "$runner" evaluate
test ! -e "$KW_OUTPUT"
test "$(wc -l <"$GITHUB_OUTPUT")" -eq 2
printf 'Verified passing and blocked bundles, observe and block modes, fixed SHAs, trusted policy, and execution errors.\n'
