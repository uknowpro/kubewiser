# Network dependency review / 네트워크 의존성 검토

Run the example from the root of the repository. These inputs describe a synthetic environment.

```sh
kubewiser scan dependencies --source docs/examples/network-migration/before.yaml \
  --flows docs/examples/network-migration/before.jsonl

kubewiser compare network \
  --before-source docs/examples/network-migration/before.yaml --before-policy-inventory \
  --before-flows docs/examples/network-migration/before.jsonl \
  --after-source docs/examples/network-migration/after.yaml --after-policy-inventory \
  --format html --lang ko > network-review.html
```

The internal API is newly blocked by supplied policy, the external service requires target evidence, and the cache remains allowed by supplied policy. The saved flow history is limited to the current example environment. IP observations are kept distinct from hostnames unless a mapping establishes their relationship.

Each side accepts exactly one local manifest, saved snapshot or unpacked Helm chart. The corresponding flags are `--before-source`, `--before-snapshot`, or `--before-chart`, and the same flags with the `--after-` prefix. Helm can take explicit values, release, namespace and target version. `--mapping` accepts a JSON object with `workloads`, `endpoints`, and `required`; mappings have `from` and `to` identities. Use the workload and destination objects from a JSON report as identity examples.

For CI, add `--gate docs/examples/network-migration/ci-gate.json` to the comparison. Exit 0 means no blocking gate decision, 1 means the report was written with a blocking decision, and 2 means usage, input or output failed. The sample intentionally exits 1 for the internal API. An exception specifies the exact required `path`, `condition`, `owner`, `reason`, and `expires_on` (inclusive UTC date). `--redact-external-addresses` hides external hostnames and IPs in the resulting report after evaluation. Workload and Service identities remain available to the reviewers.

Use the inventory flag only for supplied policies covering both endpoints. Namespace-scoped snapshots cannot establish cross-namespace policy coverage. A local policy result describes the supplied configuration. Saved Hubble records describe observations at their own times. External connectivity, DNS, routing and application behavior require target environment evidence. This command performs local analysis without sending packets or contacting either cluster.

`plan upgrade --source PATH --after PATH --from VERSION --to VERSION --network-review` adds network rows to the upgrade matrix. `--network-policy-inventory` declares complete supplied inventories for both sides. `--flows` and `--after-flows` supply separate evidence. Reports default to JSON; use `--format text|markdown|html` and `--lang en|ko` for readable output.

`demo-app` 예제에서는 내부 API가 정책상 새로 차단되고, 외부 서비스는 대상 근거 확인이 필요하며, 캐시는 정책상 허용이 유지됩니다. 실제 DNS·라우팅·서비스 동작은 대상 검증 결과가 필요합니다. 환경별 정책 판정과 저장된 관측 기록은 보고서에서 별도로 확인할 수 있습니다.

## Runtime inventory

Add `--runtime-review` to an upgrade plan with `--after` to compare supplied Nodes' OS, architecture, kernel and container runtime. `--runtime-evidence FILE` accepts `target_platform`, `image_indexes`, `dockerfiles`, `current_cgroups`, `target_cgroups`, and `rehearsals`. Node cgroup entries use `node` and `mode`. Dockerfile entries use an exact target workload `image` plus a local `dockerfile` path relative to the command's working directory. Rehearsals carry `environment` (`current` or `target`), `image`, `runtime`, and `result`. The report independently checks whether each rehearsal image occurs in its declared environment.

Run the combined `demo-app` fixture from the repository root to see API removals, OCI descriptors, cgroup modes, runtime inventory and network policy in the same matrix:

```sh
demo=docs/examples/network-migration
kubewiser plan upgrade --source "$demo/before.yaml" --after "$demo/after.yaml" \
  --namespace demo --from 1.24 --to 1.33 --network-review --network-policy-inventory \
  --cgroup-evidence "$demo/runtime/cgroups.json" --runtime-evidence "$demo/runtime/evidence.json"
```

The fixture supplies synthetic containerd and CRI-O records and an inconclusive target rehearsal result. It demonstrates review of supplied records; live execution and inspection require their own evidence. A Dockerfile link can also supply a named `build_target`. The report separates the selected output-stage declaration from preceding declarations and stages listed later. Without a supplied target, the last `FROM` is treated as the default output stage. These labels describe the Dockerfile and the supplied binding.

## OpenShift migration review

`plan upgrade --after PATH --platform-evidence FILE` adds an offline platform review. The JSON file includes `current` and `target` objects with `distribution` and `version`. Optional `route_mappings` map a `route` to a `target_service`, both as `namespace/name`. Optional `scc_bindings` associate a target `workload` (the exact resource ID in the manifest review) with an `scc` from the supplied target manifests. The report evaluates selected declared Route and SCC fields and surfaces target Pod Security Admission labels. Target admission and route behavior require separate validation.

## Shutdown and storage

Use `--assurance-evidence FILE` with `plan upgrade --after PATH`. The JSON object accepts `shutdown` entries from supplied staging rehearsals, `storage_classes` mappings using `from` and `to`, and `restore` evidence. Shutdown entries identify an exact `workload` resource ID, `environment`, `protocol`, RFC 3339 timestamps `sigterm`, `endpoint_removed`, and `process_exited`, a `shared_clock` assertion, and request counts. Supply one entry per workload, environment, and protocol. The counts describe the cohort active at SIGTERM; record newly accepted requests or sessions separately in `new_after_signal`.

| Protocol | Observation in the supplied rehearsal |
| --- | --- |
| `http` | Number of active requests completing, failing, or timing out. |
| `sse` | `transport.sse.final_event_streams` counts active streams that received the last expected test event. `event_gap_streams` counts streams with gaps in the expected event sequence, including across reconnects when exercised. |
| `websocket` | `transport.websocket.close_handshakes` counts active connections that exchanged Close frames. `abnormal_disconnects` counts active connections that ended without the expected handshake. |
| `grpc` | `transport.grpc.terminal_statuses` counts active RPCs whose terminal gRPC status reached the client. `transport_resets` counts active RPCs whose transport reset before a terminal status. |

Explicit zero counters establish observed absence within the test cohort. Missing protocol counters leave coverage incomplete. Restore entries identify a target `pvc` as `namespace/name` and provide RPO/RTO objectives, measured data age and recovery duration in seconds, and an integrity result. An empty object enables the static PVC and StorageClass comparison.

## Source, change impact and MCP

- Add `--go-source PATH --go-workload GROUP/KIND/NAMESPACE/NAME` to `scan dependencies` for local Go `net/http` calls. Use an empty group for built-in core resources, for example `/Pod/demo/demo-app`. Literal URLs and simple `os.Getenv("VAR")` expressions are supported, including a local short declaration that is never reassigned or addressed. Lookups use supplied literal environment declarations and ConfigMaps. Use `--go-container NAME` to resolve lookups in multi-container workloads. Test files and `testdata`, nested `vendor` directories, and generated files can be opted in separately with `--go-include-tests`, `--go-include-vendor`, and `--go-include-generated`. Secret references, mutable expressions, and client methods require further evidence.
- Add `--impact-evidence FILE` to `plan upgrade --network-review --after PATH` to connect changed Service selectors, NetworkPolicies and ConfigMaps to supplied workload dependencies. The `impact_review.service_selectors` result includes before/after backend candidates, separates observed Pods from template candidates, and links client workloads. It reports changes among supplied selector matches; live endpoint selection requires separate evidence. An empty JSON object enables Kubernetes-only checks. Optional `terraform_plan` points to saved plan JSON and `services` maps managed `kubernetes_service_v1` `address` values to `namespace/name` `service` references. The command reads action names and displays workload links.
- Optional `changed_node_pools` lists pool names from an approved change plan. Kubewiser also detects differences between unambiguous supplied Node inventories and cgroup transitions from `--cgroup-evidence`. In `impact_review.node_pools`, each workload path links its current and target placement evidence with matching drain and PDB findings, and the parent pool carries its cgroup comparison. Missing Node, placement, or PDB evidence stays visible. The report covers declared and supplied observations; it cannot establish eviction or rescheduling outcomes.
- Start `kubewiser mcp --input PATH --namespace NAME --review-target PATH` to enable the fixed-scope `compare_network` tool. `--flows`, `--review-target-flows`, and `--review-policy-inventory` configure the saved evidence and coverage.
- Start `kubewiser mcp --input PATH --namespace NAME --dependency-review` to enable `scan_dependencies`. Set the Go source binding, `--flows`, and `--policy-inventory` at startup when needed. Tool calls take an empty arguments object and use the configured inputs.
