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

Hubble inputs are newline-delimited flow JSON objects, either wrapped in `flow` or provided directly. Use saved exports with source and destination Pod fields or IPs, verdicts, and TCP, UDP, or SCTP destination ports. Keep original `flow.time` values when available. The comparison records UTC intervals and counts separately for forwarded and dropped records attached to each path. Each interval counts all matching records and identifies how many supplied timestamps. The first and last times come from those timestamped records. The report keeps the policy verdict and the association with the destination Service or Pod alongside the saved observations. When `is_reply` or `isReply` is Boolean, Kubewiser records the direction and keeps request and reply groups separate in `scan network`. Legacy `reply: true` also identifies a reply. Dependency reviews exclude known replies from forward-path evidence and report how many retained records lack a known direction. A legacy `reply: false` can mean the field was omitted. [Hubble flow schema](https://github.com/cilium/cilium/blob/main/api/v1/flow/flow.proto)

Cilium exporter JSONL can include `agent_event` and `debug_event` records alongside flows. These records contribute to the total record count and the separate `exporter_events_ignored` count in comparison and bundle reports. The `scan network` JSON prints the ignored exporter count alongside its flow groups. Flow groups, observation intervals and gate decisions use the retained flow records. Invalid or truncated flow records stop the review and report the line and processed counts. [Cilium exporter event schema](https://github.com/cilium/cilium/blob/main/api/v1/observer/observer.proto#L1192-L1233)

If the export contains `lost_events` notices or relay node status notices indicating limited coverage, the report retains the available observations and adds `flow_coverage` to the relevant environment. A path without a matching record in that environment is marked `flow_capture_incomplete`. Counts describe the supplied notices and observed losses, and the policy inventory is evaluated separately. [Hubble response schema](https://github.com/cilium/cilium/blob/main/api/v1/observer/observer.proto) · [Hubble relay node states](https://github.com/cilium/cilium/blob/main/api/v1/relay/relay.proto)

An optional local JSON file can record the original collection request. This example includes the declared cluster and source namespace, a time window, and a namespace filter.

```json
{
  "cluster_id": "inventory/demo",
  "source_namespace": "demo",
  "since": "2026-11-24T00:00:00Z",
  "until": "2026-11-24T00:15:00Z",
  "allowlist": [{"source_pod": ["demo/"]}],
  "denylist": []
}
```

Pass it next to the saved flows using `scan dependencies --flows FILE --flow-capture JSON`. With `compare network`, use `--before-flow-capture` and `--after-flow-capture` for their respective flow files. With `plan upgrade --network-review --after`, use `--flow-capture` and `--after-flow-capture`. For an operator-configured MCP server, use `--flow-capture` and `--review-target-flow-capture`. Each scope file is limited to 64 KiB.

Use absolute RFC 3339 timestamps for the requested time window, or set `number` with optional `first: true` for an earliest-record limit. With `number` alone the limit refers to the latest records. Copy filter objects from the capture request or Hubble's raw filters. An omitted filter list means its contents were unavailable. The reports display this supplied request alongside timestamps of retained records and flag recorded observations outside the requested bounds. Redacted reports retain the number of supplied filters and omit their contents. [Hubble observer protocol](https://docs.cilium.io/en/latest/_api/v1/observer/README/) · [Hubble exporter filters](https://docs.cilium.io/en/latest/observability/hubble/configuration/export/)

When supplying a snapshot and Hubble flows for the same side, copy the approved inventory ID into the scope file’s optional `cluster_id` and record the requested `source_namespace`. If a declared cluster or source namespace differs from the snapshot, the report keeps the flow counts and timestamps and counts those groups as unassigned. Affected paths show `flow_source_scope_mismatch`. The observed-drop gate uses observations associated with the path.

A named review namespace scopes path evidence. When the supplied capture declares a different source namespace, its groups and timestamps are still reported, and the groups remain unassigned. The paths use `flow_source_scope_mismatch`. The observed-drop gate evaluates groups associated with the path.

`snapshot_flow_window_relation` compares the requested Hubble window with the snapshot’s collection start and finish. Disjoint windows show a coverage note and preserve historical observations. Missing time bounds can yield `undetermined`.

`flow_capture_window_relation` compares the declared time bounds on the two sides of a review. `flow_capture_scope_differences` identifies known changes in the cluster ID, source namespace, allowlist, denylist, or record selection. The comparison uses settings recorded on both sides. It compares the top-level filters as sets and preserves the contents of each filter object. The JSON contains only field names for differences, so the coverage note survives filter redaction. Different declared clusters are supported in a migration comparison, with each side's path evidence evaluated in its own scope. [Hubble observer protocol](https://github.com/cilium/cilium/blob/main/api/v1/observer/observer.proto#L890-L946)

Each side accepts exactly one local manifest, saved snapshot or unpacked Helm chart. The corresponding flags are `--before-source`, `--before-snapshot`, or `--before-chart`, and the same flags with the `--after-` prefix. Helm can take explicit values, release, namespace and target version. `--mapping` accepts a JSON object with `workloads`, `endpoints`, and `required`; mappings have `from` and `to` identities. Use the workload and destination objects from a JSON report as identity examples.

A mapping that refers to a workload or endpoint absent from the corresponding dependency inventory adds a coverage note. If it affects an unmatched path, the path is marked `cannot_compare` and the report identifies the side to review. This applies to the supplied dependency inventory. A workload may exist in its cluster even when its dependencies are absent from the supplied inputs.

A required path written with the source identity follows its explicit mapping when a unique target path is present and source evidence is missing. The target row is marked required and `cannot_compare`. Its `required_paths` field preserves the declarations that matched that row, and a CI exception must match one of those declarations and the configured condition. If several missing source requirements could refer to one target, the report keeps the source requirements separate.

Dependency discovery reads regular and init containers in Pods, Deployments, StatefulSets, DaemonSets, ReplicaSets, Jobs and CronJobs. Endpoint-like configuration can use supported URLs, `host:port`, or bracketed IPv6 with a port. The analyzer limits each environment to 10,000 dependency paths and 100,000 environment entries and matching operations. Hubble inputs are limited to 10,000 nonblank records, 16 MiB per file and 1 MiB per record. A later unresolved `envFrom` import can override earlier values sharing its prefix, so the analyzer leaves those values unresolved. Explicit environment variables still take precedence. For ConfigMap evidence, `key` identifies the data key and `environment_key` identifies the environment variable that uses it.

Unresolved configuration has its own destination evidence in scan results and in each environment of a comparison. The evidence identifies the workload, container, configuration key or import location, and reason, without copying raw values or Secret references. An unresolved `envFrom` entry identifies the whole import because its effective keys are unknown. These entries provide follow-up evidence and are outside policy and CI gate matching. Each environment retains up to 1,000 detailed entries and reports how many additional details were omitted.

For literal IP destinations, the policy review shows source egress from supplied `NetworkPolicy` rules, including CIDRs, exceptions, protocols and port ranges. Literal IPs matching supplied Pod, Service or Node addresses require endpoint-specific evidence. For hostnames, rules independent of the destination address can show egress intent. A rule that depends on a CIDR, destination selector or named port remains unknown without matching destination evidence. An allowed hostname still requires target DNS and network checks. Use the readable report to identify routing, firewall and CNI address translation checks. [Kubernetes NetworkPolicy](https://kubernetes.io/docs/concepts/services-networking/network-policies/)

Dependency and comparison JSON use `schema_version: v1`. Optional evidence and scope fields can be added within `v1`. Consumers should ignore unfamiliar optional fields and retain unknown status values. Changing an existing field's meaning or type requires a new schema version.

For CI, add `--gate docs/examples/network-migration/ci-gate.json` to the comparison. Exit 0 means no blocking gate decision, 1 means the report was written with a blocking decision, and 2 means usage, input or output failed. The sample intentionally exits 1 for the internal API. An exception specifies the exact required `path`, `condition`, `owner`, `reason`, and `expires_on` (inclusive UTC date). `--redact-external-addresses` hides external hostnames and IPs in the resulting report after evaluation. Workload and Service identities remain available to the reviewers.

Each gate decision records the matched exception's declared path, owner, reason and UTC expiry. The readable report puts these details next to the affected network path and its next check. If multiple declarations match the same logical path and condition, the exception with the latest expiry applies. Either address-redaction option hides the exception's owner and free-text reason while preserving the decision, expiry and a redacted path.

Run the example CI check with an installed Kubewiser binary and a new directory for reports:

```sh
bash docs/examples/network-migration/review-ci.sh kubewiser ./network-ci-reports
```

The example writes `baseline.json` for the baseline against itself and `candidate.json` for the baseline against `after.yaml`, both using the same required paths. Pass a candidate manifest as the third argument to review it instead. The bundled baseline passes and the candidate fails. Configure CI to retain both reports even when the step fails. If an input fails to load, the corresponding output may be empty and the step returns 2.

Use `--redact-addresses` with `scan dependencies` or `compare network` to replace destination names, observed addresses, and policy backend references with report-local aliases. The comparison reuses aliases across both environments and required path references and preserves ports, policy results, counts, and CI gate decisions. Workload identities, policy names, configuration keys, and source filenames remain visible. Aliases are scoped to one report.

When collecting reports across projects, supply a stable `--project` identifier. Use `--environment` for `scan dependencies` and `--before-environment` and `--after-environment` for `compare network`. In JSON, key an environment by its `project` and `environment` scope fields and a workload by that environment plus the workload's group, kind, namespace, and name. Use the corresponding side's scope for a comparison row. With no labels, the existing `current` and `target` defaults apply. For MCP, set `--project`, `--environment`, and the optional `--review-target-environment` when starting the server.

Use the inventory flag only for supplied policies covering both endpoints. Namespace-scoped snapshots cannot establish cross-namespace policy coverage. A local policy result describes the supplied configuration. Saved Hubble records describe observations at their own times. External connectivity, DNS, routing and application behavior require target environment evidence. This command performs local analysis without sending packets or contacting either cluster.

If policy or Service backend evaluation reaches a limit, the environment's `policy_evaluation_coverage` reports total and limited paths, paths with assessed backend results, assessed backend pairs, and work units used. Each limited path retains its reason and available backend results. Where the full candidate count is known, `candidate_pairs` shows how many endpoint pairs were eligible. A limited path keeps an unknown overall policy result even when individual pairs were assessed.

For an ingress or egress peer rule that looks up namespace labels, the backend result identifies the Namespace and whether its labels were supplied. The endpoint references and `policy_refs` identify the Pods or templates and NetworkPolicies used for the pair. Paths with `hostNetwork` endpoints or unsupported policy resources surface those limits. Use the target CNI's behavior when validating those paths. [Kubernetes NetworkPolicy selectors and host networking](https://kubernetes.io/docs/concepts/services-networking/network-policies/)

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

The runtime report's `dockerfile_bindings` associate each linked image with the target workloads using it. For each workload, the report shows supplied Node bindings or candidate pools, alongside cgroup modes recorded for those Nodes. An image can appear in several workloads with different placements. Missing or ambiguous Node evidence stays visible, and candidate pools still require scheduler and application verification.

## OpenShift migration review

`plan upgrade --after PATH --platform-evidence FILE` and `plan aks --after PATH --platform-evidence FILE` include offline platform evidence in the plan. The JSON file includes `current` and `target` objects with `distribution`, `version` and an optional `features` array of supplied feature names. An omitted feature list indicates missing information. An explicit empty array is retained in the report. Optional `route_mappings` map a `route` to a `target_service`, both as `namespace/name`. Optional `scc_bindings` associate a target `workload` (the exact resource ID in the manifest review) with an `scc` from the supplied target manifests. The report evaluates selected declared Route and SCC fields and surfaces target Pod Security Admission labels. Target admission and route behavior require separate validation.

Use optional `namespace_mappings` entries with `from` and `to` when a namespace is renamed. Kubewiser matches a source Route to a same-named Route in the mapped namespace and reports missing or duplicate Namespace and Service declarations. When a supplied target Route declares a Service that differs from `route_mappings`, the report flags the conflict. If the destination uses a different ingress resource, an explicit Service mapping can still supply the backend reference for review.

When a Route declares `targetPort`, a name is checked against the Service port name used by generated endpoints. A number is checked against the backend port. A numeric Route with a named Service target or a selectorless Service may need saved `EndpointSlice` or `Endpoints` port evidence. The report checks active alternate backends and distinguishes explicit declaration conflicts from missing port evidence. Verify endpoint readiness and reachability in the target environment. [OpenShift Route API](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/network_apis/route-route-openshift-io-v1)

For edge TLS, verify frontend certificate identity and the HTTP backend. For reencrypt TLS, verify the backend TLS identity and trust configuration, such as Gateway `BackendTLSPolicy`. For passthrough TLS, verify SNI routing, the backend certificate and controller passthrough support. [Gateway API TLS guide](https://gateway-api.sigs.k8s.io/guides/user-guides/tls/) · [Kubernetes Ingress](https://kubernetes.io/docs/concepts/services-networking/ingress/)

The SCC review checks declared UID requirements, `fsGroup` and supplemental group ranges, added capabilities, and declared volume types against the named SCC. It reports missing ranges for strategies that depend on target namespace allocations and flags projected volumes where the service-account projection exception needs verification. These are checks of supplied declarations. SCC selection and target admission require separate evidence. [OpenShift SCC API](https://github.com/openshift/api/blob/master/security/v1/types.go) · [OpenShift SCC validation](https://github.com/openshift/apiserver-library-go/blob/master/pkg/securitycontextconstraints/sccmatching/provider.go)

## Shutdown and storage

Use `--assurance-evidence FILE` with `plan upgrade --after PATH`. The JSON object accepts `shutdown` entries from supplied staging rehearsals, `storage_classes` mappings using `from` and `to`, and `restore` evidence. Shutdown entries identify an exact `workload` resource ID, `environment`, `protocol`, RFC 3339 timestamps `sigterm`, `endpoint_removed`, and `process_exited`, a `shared_clock` assertion, and request counts. Supply one entry per workload, environment, and protocol. The counts describe the cohort active at SIGTERM; record newly accepted requests or sessions separately in `new_after_signal`.

The Kubernetes rehearsal set `endpoint_removed` when the watched EndpointSlice stopped listing the Pod's address. It recorded the earlier `ready=false` transition separately. The EndpointSlice watch gives the observation time, and Kubernetes reported container `finishedAt` at whole-second precision in this run.

In the follow-up ClusterIP rehearsal, a surviving backend continued to serve traffic while the other Pod terminated. The `http` evidence counted new requests accepted by the terminating Pod using its recorded acceptance timestamps. The streaming evidence tracked the existing SSE, WebSocket and gRPC sessions separately.

Shutdown rows include declared grace periods, readiness probes and preStop hooks for both workloads alongside related replica and PDB findings. Storage rows connect workloads to supplied PVC, class and PV declarations. They show the provisioner, binding mode, access mode, CSI driver and local or topology constraints where supplied. The review flags a PV `claimRef` that disagrees with the referenced claim's name, namespace or supplied UID. StorageClass mapping rows identify missing or duplicate classes and flag claims or StatefulSet templates that disagree with an explicit mapping.

The comparison identifies changed provisioners, binding modes, access modes, CSI driver declarations, and topology conditions. A supplied StorageClass with an omitted binding mode uses Kubernetes' `Immediate` default in the comparison. Topology shows alternative terms with `OR` and requirements within a term with `AND`. A target PV whose declared access modes omit a requested PVC mode is flagged for action. Verify compatible Nodes and storage placement before a rollout. [StorageClasses](https://kubernetes.io/docs/concepts/storage/storage-classes/) · [PersistentVolumes](https://kubernetes.io/docs/concepts/storage/persistent-volumes/)

StatefulSet storage rows show how many supplied PVC declarations match the desired ordinals from `replicas` and `ordinals.start`. They associate supplied PVCs by the generated claim name and flag ambiguous template prefixes. Supplied claims outside the desired range remain visible for retention review. A name match identifies a supplied declaration whose ownership and actual binding still need verification. [Kubernetes StatefulSet storage](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/#volume-claim-templates) · [Controller claim-name implementation](https://github.com/kubernetes/kubernetes/blob/master/pkg/controller/statefulset/stateful_set_utils.go)

| Protocol | Observation in the supplied rehearsal |
| --- | --- |
| `http` | Number of active requests completing, failing, or timing out. |
| `sse` | `transport.sse.final_event_streams` counts active streams that received the last expected test event. `event_gap_streams` counts streams with gaps in the expected event sequence, including across reconnects when exercised. |
| `websocket` | `transport.websocket.close_handshakes` counts active connections that exchanged Close frames. `abnormal_disconnects` counts active connections that ended without the expected handshake. |
| `grpc` | `transport.grpc.terminal_statuses` counts active RPCs whose terminal gRPC status reached the client. `transport_resets` counts active RPCs whose transport reset before a terminal status. |

Explicit zero counters establish observed absence within the test cohort. Missing protocol counters leave coverage incomplete. Restore entries identify a target `pvc` as `namespace/name` and provide RPO/RTO objectives, measured data age and recovery duration in seconds, and an integrity result. An empty object enables the static PVC and StorageClass comparison.

Storage findings identify each exceeded objective and failed integrity check. Unavailable measurements are listed individually. A known breach or failed integrity check still requires action when other measurements are unavailable.

The single-node CSI Hostpath rehearsal measured data age at the simulated overwrite. Recovery time ran from the restore PVC request until a new Pod read the original file and verified its checksum. The evidence file carried both observations rounded up to whole seconds.

## Source, change impact and MCP

- Add `--go-source PATH --go-workload GROUP/KIND/NAMESPACE/NAME` to `scan dependencies` for local Go `net/http` calls. Use an empty group for built-in core resources, for example `/Pod/demo/demo-app`. Literal URLs and simple `os.Getenv("VAR")` expressions are supported, including a local short declaration that is never reassigned or addressed. Lookups use supplied literal environment declarations and ConfigMaps. Use `--go-container NAME` to resolve lookups in multi-container workloads. Test files and `testdata`, nested `vendor` directories, and generated files can be opted in separately with `--go-include-tests`, `--go-include-vendor`, and `--go-include-generated`. Secret references, mutable expressions, and client methods require further evidence.
- Directory scans skip standalone Go tools with a build constraint of `ignore`. Pass a tool's file explicitly to inspect its HTTP calls. Other build constraints remain in scope because an offline scan may review a workload for a different target platform.
- Add `--impact-evidence FILE` to `plan upgrade --network-review --after PATH` to connect changed Service selectors, NetworkPolicies and ConfigMaps to supplied workload dependencies. The `impact_review.service_selectors` result includes before/after backend candidates, separates observed Pods from template candidates, and links client workloads. It reports changes among supplied selector matches; live endpoint selection requires separate evidence. An empty JSON object enables Kubernetes-only checks. Optional `terraform_plan` points to saved plan JSON and `services` maps managed `kubernetes_service_v1` `address` values to `namespace/name` `service` references. The command reads action names and displays workload links. `impact_review.terraform_paths_by_service` lists supplied workload dependencies for each changed service in the plan, with separate policy and flow observation states before and after the change.
- A Terraform `delete` action can map to a Service supplied only in the current manifests. The impact report retains client paths to that Service and their current observations.
- Optional `changed_node_pools` lists pool names from an approved change plan. Kubewiser also detects differences between unambiguous supplied Node inventories and cgroup transitions from `--cgroup-evidence`. In `impact_review.node_pools`, each workload path links its current and target placement evidence with matching drain and PDB findings, and the parent pool carries its cgroup comparison. Missing Node, placement, or PDB evidence stays visible. The report covers declared and supplied observations; it cannot establish eviction or rescheduling outcomes.
- Start `kubewiser mcp --input PATH --namespace NAME --review-target PATH` to enable the fixed-scope `compare_network` tool. `--flows`, `--review-target-flows`, and `--review-policy-inventory` configure the saved evidence and coverage.
- Start `kubewiser mcp --input PATH --namespace NAME --dependency-review` to enable `scan_dependencies`. Set the Go source binding, `--flows`, and `--policy-inventory` at startup when needed. Tool calls take an empty arguments object and use the configured inputs.
