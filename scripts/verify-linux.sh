#!/usr/bin/env bash
# Run against a locally built standalone binary; no cluster or external network required.
set -euo pipefail
binary=$(realpath "${1:?pass a kubewiser binary}")
root=$(cd "$(dirname "$0")/.." && pwd)
verify_dir=$(mktemp -d)
trap 'rm -rf "$verify_dir"' EXIT
"$binary" --version
cgroup_exit=0
"$binary" scan cgroup --source "$root/docs/examples/cgroup/workload.yaml" --cgroup-evidence "$root/docs/examples/cgroup/pools.json" --target-version 1.36 > "$verify_dir/cgroup.json" || cgroup_exit=$?
if [ "$cgroup_exit" -ne 1 ]; then echo 'ERROR: cgroup review exit code'; exit 1; fi
lifecycle_exit=0
"$binary" scan lifecycle --source "$root/docs/examples/lifecycle.yaml" --profile "$root/docs/examples/lifecycle-project.json" > "$verify_dir/lifecycle.json" || lifecycle_exit=$?
if [ "$lifecycle_exit" -ne 1 ]; then echo 'ERROR: lifecycle findings exit code'; exit 1; fi
"$binary" scan cel --source "$root/docs/examples/advanced/cel.yaml" > "$verify_dir/cel.json"
"$binary" generate --profile "$root/docs/examples/advanced/project.json" --output "$verify_dir/configured" > "$verify_dir/configured.json"
"$binary" plan aks --source "$root/docs/examples/manifest.yaml" --profile "$root/docs/examples/project/aks.json" --format json > "$verify_dir/plan.json"
"$binary" plan aks --source "$root/docs/examples/manifest.yaml" --profile "$root/docs/examples/project/aks.json" --format html --lang ko > "$verify_dir/plan.html"
"$binary" generate --profile "$root/docs/examples/project/aks.json" --output "$verify_dir/drafts" > "$verify_dir/generated.json"
if "$binary" generate --profile "$root/docs/examples/project/aks.json" --output "$verify_dir/drafts" > /dev/null 2>&1; then
  echo 'ERROR: output directory was overwritten' >&2; exit 1
fi
"$binary" scan helm --target-version 1.35 --namespace review "$verify_dir/drafts/chart" > "$verify_dir/helm.json"
demo="$root/docs/examples/network-migration"
gate_exit=0
bash "$demo/review-ci.sh" "$binary" "$verify_dir/network-review" || gate_exit=$?
if [ "$gate_exit" -ne 1 ]; then echo 'ERROR: network review gate exit code'; exit 1; fi
(
  cd "$root"
  "$binary" plan upgrade --source "$demo/before.yaml" --after "$demo/after.yaml" \
    --namespace demo --from 1.24 --to 1.33 --network-review --network-policy-inventory \
    --cgroup-evidence "$demo/runtime/cgroups.json" --runtime-evidence "$demo/runtime/evidence.json"
) > "$verify_dir/combined-review.json"
VERIFY_DIR="$verify_dir" python3 - <<'PY'
import json, os
from pathlib import Path
p=Path(os.environ['VERIFY_DIR']);plan=json.loads((p/'plan.json').read_text())
assert plan['status']=='review_required'
cg=json.loads((p/'cgroup.json').read_text())
assert cg['cgroup']['pools'][0]['status']=='mode_change'
assert any(a['id']=='KW-CGROUP-V1-REFERENCE' for a in cg['actions'])
life=json.loads((p/'lifecycle.json').read_text())
assert len(life['lifecycle']['findings']) == 8
assert any(f['status']=='identification_required' for f in life['lifecycle']['findings'])
assert not json.loads((p/'cel.json').read_text())['actions']
assert json.loads((p/'configured/nodepool.auto.tfvars.json').read_text())['enable_canary_pool'] is False
assert any(a['id']=='KW-AKS-ROUTE' for a in plan['actions'])
assert any(a['id']=='KW-API-REMOVED' and a['before_version']=='1.25' for a in plan['actions'])
assert '<html' in (p/'plan.html').read_text()
assert json.loads((p/'helm.json').read_text())['report']['documents']==0
baseline=json.loads((p/'network-review/baseline.json').read_text())
network=json.loads((p/'network-review/candidate.json').read_text())
assert baseline['gate']['status']=='passed' and baseline['gate']['required_rows']==1
assert network['counts']=={'new_policy_block':1,'needs_target_evidence':1,'policy_allow_unchanged':1}
assert network['gate']['status']=='failed'
assert network['gate']['decisions'][0]['condition']=='target_policy_block'
combined=json.loads((p/'combined-review.json').read_text())
assert combined['network_comparison']['counts']['new_policy_block']==1
assert combined['cgroup']['pools'][0]['status']=='mode_change'
assert any(row['topic']=='api' and row['status']=='action_required' for row in combined['matrix'])
assert any(row['topic']=='image-platform' and 'supplied index advertises' in row['evidence'] for row in combined['matrix'])
assert any(row['topic']=='dockerfile' and 'user-selected output-stage' in row['evidence'] for row in combined['matrix'])
resources=[{'apiVersion':'v1','kind':'Service','metadata':{'name':f'service-{i}','namespace':'test'},'spec':{'ports':[{'port':80,'targetPort':8080}]}} for i in range(10000)]
(p/'large.json').write_text(json.dumps({'apiVersion':'v1','kind':'List','items':resources}))
PY
"$binary" scan files --target-version 1.35 "$verify_dir/large.json" > "$verify_dir/large-report.json"
VERIFY_DIR="$verify_dir" python3 - <<'PY'
import json, os
from pathlib import Path
r=json.loads((Path(os.environ['VERIFY_DIR'])/'large-report.json').read_text())
assert r['documents']==10000 and r['schema_checked']==10000 and not r['findings']
print('PASS: AKS plan, HTML, draft conflict, disabled Helm chart and 10,000-resource schema scan')
PY
if command -v strace > /dev/null; then
  strace -f -qq -e signal=none -e trace=network -o "$verify_dir/network.trace" "$binary" plan aks --source "$root/docs/examples/manifest.yaml" --profile "$root/docs/examples/project/aks.json" > /dev/null
  if test -s "$verify_dir/network.trace"; then
    echo 'ERROR: unexpected network system call during offline AKS plan' >&2; cat "$verify_dir/network.trace"; exit 1
  fi
  strace -f -qq -e signal=none -e trace=network -o "$verify_dir/cel-network.trace" "$binary" scan cel --source "$root/docs/examples/advanced/cel.yaml" > /dev/null
  if test -s "$verify_dir/cel-network.trace"; then
    echo 'ERROR: unexpected network call during CEL validation' >&2; exit 1
  fi
  lifecycle_exit=0
  strace -f -qq -e signal=none -e trace=network -o "$verify_dir/lifecycle-network.trace" "$binary" scan lifecycle --source "$root/docs/examples/lifecycle.yaml" > /dev/null || lifecycle_exit=$?
  if [ "$lifecycle_exit" -ne 1 ] || test -s "$verify_dir/lifecycle-network.trace"; then
    echo 'ERROR: lifecycle scan failed or made network calls' >&2; exit 1
  fi
  cgroup_exit=0
  strace -f -qq -e signal=none -e trace=network -o "$verify_dir/cgroup-network.trace" "$binary" scan cgroup --source "$root/docs/examples/cgroup/workload.yaml" --cgroup-evidence "$root/docs/examples/cgroup/pools.json" --target-version 1.36 > /dev/null || cgroup_exit=$?
  if [ "$cgroup_exit" -ne 1 ] || test -s "$verify_dir/cgroup-network.trace"; then
    echo 'ERROR: cgroup review failed or made network calls' >&2; exit 1
  fi
  strace -f -qq -e signal=none -e trace=network -o "$verify_dir/dependency-network.trace" \
    "$binary" compare network --before-source "$demo/before.yaml" --after-source "$demo/after.yaml" > /dev/null
  if test -s "$verify_dir/dependency-network.trace"; then
    echo 'ERROR: unexpected network call during dependency comparison' >&2; exit 1
  fi
  echo 'PASS: no network system calls during offline AKS plan, CEL, lifecycle and cgroup validation'
else
  echo 'SKIP: strace unavailable; network syscall check not performed'
fi
