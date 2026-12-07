#!/usr/bin/env bash
# Compare the checked-in baseline with a proposed manifest using local inputs.
set -euo pipefail

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
  echo 'Usage: review-ci.sh KUBEWISER NEW_REPORT_DIRECTORY [CANDIDATE_MANIFEST]' >&2
  exit 2
fi

binary=$1
reports=$2
demo=$(cd "$(dirname "$0")" && pwd)
candidate=${3:-"$demo/after.yaml"}
if ! mkdir -- "$reports"; then
  exit 2
fi

compare() {
  "$binary" compare network --before-source "$demo/before.yaml" --before-flows "$demo/before.jsonl" \
    --after-source "$1" --before-policy-inventory --after-policy-inventory \
    --gate "$demo/ci-gate.json" --format json
}

baseline_status=0
candidate_status=0
compare "$demo/before.yaml" > "$reports/baseline.json" || baseline_status=$?
compare "$candidate" > "$reports/candidate.json" || candidate_status=$?

printf 'Network gate exits: baseline=%d candidate=%d. Reports: %s\n' \
  "$baseline_status" "$candidate_status" "$reports"
if [ "$baseline_status" -ge 2 ] || [ "$candidate_status" -ge 2 ]; then
  exit 2
fi
if [ "$baseline_status" -ne 0 ] || [ "$candidate_status" -ne 0 ]; then
  exit 1
fi
