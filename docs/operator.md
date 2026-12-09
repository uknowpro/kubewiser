# Kubewiser operator

The optional operator compares saved manifests and Hubble records from ConfigMaps in its own namespace. It uses the same analysis as the CLI and updates the status subresource of a `NetworkReview`. Deploy a controller image built from `Dockerfile.operator`, or build `./cmd/kubewiser-operator` for your platform.

To build and identify a local image from a clean checkout, set the version and commit at build time. The image includes the project license and third-party notices. Inspect the OCI version and revision labels, then compare them with `kubewiser-operator --version`. [OCI image metadata](https://github.com/opencontainers/image-spec/blob/main/annotations.md#pre-defined-annotation-keys)

```sh
version=v0.0.0-local
commit=$(git rev-parse HEAD)
image="kubewiser-operator:$version"
docker build -f Dockerfile.operator \
  --build-arg KUBEWISER_VERSION="$version" --build-arg KUBEWISER_COMMIT="$commit" \
  -t "$image" .
docker image inspect "$image" --format '{{json .Config.Labels}}'
docker run --rm "$image" --version
```

```sh
helm upgrade --install kubewiser ./charts/kubewiser -n demo --create-namespace \
  --set image.repository=REGISTRY/kubewiser-operator --set image.tag=VERSION
kubectl -n demo create configmap demo-current --from-file=manifest.yaml=docs/examples/network-migration/before.yaml \
  --from-file=flows.jsonl=docs/examples/network-migration/before.jsonl
kubectl -n demo create configmap demo-target --from-file=manifest.yaml=docs/examples/network-migration/after.yaml
kubectl -n demo create configmap demo-gate --from-file=gate.json=docs/examples/network-migration/ci-gate.json
```

To install a verified image by its manifest SHA-256, set `image.digest` to the registry's `sha256:...` value. The chart uses the digest when both it and a tag are set. [Kubernetes image digests](https://kubernetes.io/docs/concepts/containers/images/#image-pull-policy)

```sh
helm upgrade --install kubewiser ./charts/kubewiser -n demo --create-namespace \
  --set-string image.repository=REGISTRY/kubewiser-operator \
  --set-string image.digest="$OPERATOR_DIGEST"
```

If a capture request was saved with a flow export, include it as `flow-capture.json` in the ConfigMap containing `flows.jsonl`. [Capture scope format](network-review.md)

```yaml
apiVersion: assurance.kubewiser.io/v1alpha1
kind: NetworkReview
metadata:
  name: demo-app
  namespace: demo
spec:
  currentConfigMap: demo-current
  targetConfigMap: demo-target
  currentPolicyInventory: true
  targetPolicyInventory: true
  gateConfigMap: demo-gate
  intervalSeconds: 300
```

Inspect the status with `kubectl -n demo get networkreview demo-app -o yaml`. Status reports the observed generation, resource versions of the inputs and optional gate, last attempt, last successful calculation, counts and up to 20 summary rows. `toolVersion` and `toolCommit` identify the Operator that performed the recorded attempt. Save the object as JSON and run `kubewiser review operator --input FILE` to read that provenance and the gate result offline. The Linux release archive’s `kubewiser-operator --version` reports the archive’s version and commit. A request without a Ready condition is awaiting its first run. The Ready reason identifies a completed review, missing ConfigMap, invalid spec or failed evaluation. Consult the findings for the actual policy results.

Use `last_attempt` and `last_success` in the offline summary to compare review attempts. `observed_generation` identifies the generation the Operator evaluated. `current_resource_version`, `target_resource_version` and `gate_resource_version` preserve the available Kubernetes versions of the saved inputs. An input replacement can advance a resource version within the same generation. A missing-input result shows the previous success time once a review has succeeded. A `stale` result describes the observed generation until the new one is evaluated.

The controller attempts a new generation on its next poll and rechecks an existing generation after `spec.intervalSeconds`. Helm's `pollInterval` controls how often the controller lists requests. The default is 15 seconds, and the supported range is 5 to 60 seconds. Evaluation has a 30-second deadline. A concurrent Kubernetes status update is retried against the next list result. Save the input and gate files with the exported report to retain a reproducible result across runs. The comparison guide shows how to write the HTML report to a local path of your choice. [Network comparison](network-review.md)

The service account lists review requests, gets ConfigMaps and updates review status in its own namespace. Supply non-secret saved evidence in a namespace with intentional access controls. The controller performs no network connectivity probes and creates no test workloads. Helm keeps the CRD on chart uninstall; follow normal cluster ownership procedures when retiring it.

The chart was installed and upgraded with Helm 3.19 against an isolated upstream Kubernetes 1.35 API server and etcd on Windows. The reconciler used the chart's service-account token to evaluate the demo and persist a `ReviewComplete` condition, input resource versions and one blocking gate decision. The API denied access outside the review namespace and to Secrets, Pods, Nodes and the review spec. Helm uninstall removed the release-owned resources and kept the CRD and its review. [Upstream envtest release](https://github.com/kubernetes-sigs/controller-tools/releases/tag/envtest-v1.35.0)

In a separate network-isolated Linux guest, K3s 1.35.0 with containerd 2.2.0 scheduled the Operator image built from the current worktree. The Pod used a bridge CNI address and a local forwarder for the Kubernetes API Service. It evaluated the same demo with its mounted service account and wrote `ReviewComplete` with one blocking gate decision. Helm upgraded the Deployment and uninstalled it while retaining the CRD and review. [K3s release](https://github.com/k3s-io/k3s/releases/tag/v1.35.0%2Bk3s1)

A later isolated K3s run used the image exported by BuildKit and the CLI from the same release checkout. The operator stopped with one gate block recorded. During the stop, the target ConfigMap was removed and the last review status stayed available. After restart, the next attempt reported `EvidenceMissing` and kept the previous `lastSuccess`. Restoring the target ConfigMap with the passing manifest produced a new resource version and a successful review in the same `NetworkReview` generation. The saved status and the offline CLI summary agreed on the image’s version and commit. [Build and runtime evidence](platform-follow-up.md#operator-이미지-재현)

## Compare a saved result with a PR review

Export the NetworkReview JSON while the cluster is available. To compare it offline with a verified PR review, pass the bundle directory or ZIP to `--review`.

```sh
kubectl -n demo get networkreview demo-app -o json > operator.json
kubewiser review operator --input operator.json --review pr-review.zip
```

A successful evaluation records the SHA-256 of the exact manifest, flow, capture metadata and gate bytes it read, and whether each policy inventory was declared complete. The offline result compares those inputs and the namespace with a bundle that contains one manifest file per side. It includes the bundle review ID, base and head SHAs, analysis build, evaluation time and candidate gate outcome alongside the Operator's generation, resource versions and gate result.

| `bundle.input_status` | Meaning |
| --- | --- |
| `matched` | The namespace, input bytes and policy inventory settings agree. |
| `different` | `differing_inputs` identifies the inputs or settings that changed. |
| `operator_evidence_unavailable` | The saved object has an older status format or lacks a completed result for its current generation. |
| `unsupported_bundle_inputs` | The bundle uses Helm or multiple manifest files on one side. |

For matching inputs, `blocking_count_matches` compares the number of blocking paths. Use both evaluation times and build identifiers when reviewing outcomes, especially when exceptions have date boundaries. The command returns exit code 0 for each comparison status and 2 for invalid input or a damaged bundle. For a hosted archive, verify the trusted download hash and GitHub execution details before linking it to a saved cluster result. [PR bundle and history](platform-pilot.md#번들-및-이력) · [GitHub artifact verification](platform-pilot-acceptance.md#다운로드와-실행-정보-대조)


## Backup and restore

Keep the deployed chart version, Operator image digest and Helm values together. Save each review’s `spec`, the data in its current, target and gate ConfigMaps, and the completed `NetworkReview` object as JSON. Save any PR review ZIP that belongs to the same change and record its SHA-256 alongside it. Inspect exported values and input data before transferring a backup. Record who owns the backup and set retention and recovery objectives for the deployment.

If inputs or the Operator are unavailable, verify a retained PR ZIP with `kubewiser review verify --archive FILE` and open its HTML report. Read the saved cluster decision with `kubewiser review operator --input FILE`. Each contains evidence from the time it was generated.

For a restore rehearsal, use an isolated test cluster and keep the original namespace name. The Operator scopes the analysis to its namespace, so a different name can change which saved workloads it evaluates. Install the chart with the saved values and set `image.digest` to the recorded manifest digest. Check the running Pod's image ID against the recorded image. Recreate the ConfigMaps from their saved data and the `NetworkReview` from its saved `spec`. Let the Operator compute status for the restored objects. Compare input bytes, counts and the gate result with the original evidence, and verify the copied ZIP against its recorded checksum. Check that the status points to the restored input resource versions. Record the elapsed time to a completed review.

Before upgrading, record the current Helm revision and save a completed review. After the upgrade, confirm that the new Operator processes the same resource and that reports still open. To roll back, use `helm rollback RELEASE REVISION -n NAMESPACE --wait`. Verify the running image and settings, then wait for the restored version to complete a review and compare the gate result with the saved result. Keep the saved reports for audit. [Helm rollback reference](https://helm.sh/docs/helm/helm_rollback/)

## Prometheus Operator monitoring

Enable the chart's ServiceMonitor with `monitoring.enabled=true` and include the rules with `monitoring.alertsEnabled=true`. A Prometheus instance managed by Prometheus Operator selects these objects through its ServiceMonitor and rule selectors. This example selects them in the Prometheus instance's own namespace and uses Kubernetes EndpointSlice discovery.

```yaml
spec:
  serviceDiscoveryRole: EndpointSlice
  serviceMonitorSelector: {}
  ruleSelector: {}
```

These empty selectors match all ServiceMonitors and PrometheusRules in the selected namespace. For this example, give the Prometheus service account `get`, `list` and `watch` on Services, Pods and EndpointSlices in that namespace. Check Prometheus **Targets** for the release's ServiceMonitor job and **Rules** for its workload assurance group. [Prometheus Operator discovery configuration](https://prometheus-operator.dev/docs/platform/troubleshooting/) · [Kubernetes verification](platform-follow-up.md#prometheus-operator의-자동-수집-검증)

### Forwarding Kubernetes alerts

Point the Prometheus instance at the existing Alertmanager Service. For a Service called `kubewiser-alerts` with a port named `web` in `demo`, add this under the Prometheus resource:

```yaml
spec:
  alerting:
    alertmanagers:
      - name: kubewiser-alerts
        namespace: demo
        port: web
```

Give the Prometheus service account `get`, `list` and `watch` on Services, Pods and either Endpoints or EndpointSlices in the Alertmanager namespace, according to the discovery role. Check `/api/v1/alertmanagers` on Prometheus for the active endpoint. To verify delivery, confirm the alert labels and state in Alertmanager and count notifications at the configured test receiver. Use an exact `alertname`, `namespace` and `service` match for a maintenance silence. [Alertmanager endpoint reference](https://prometheus-operator.dev/docs/api-reference/api/#monitoring.coreos.com/v1.AlertmanagerEndpoints) · [Kubernetes delivery verification](platform-follow-up.md#kubernetes에서-alertmanager까지-경보-전달)

## OpenShift monitoring

With User Workload Monitoring enabled, set `monitoring.enabled=true` for the namespaced Service and ServiceMonitor. Set `monitoring.alertsEnabled=true` for PrometheusRule resources. The controller exposes aggregate metrics for pending requests, missing ConfigMaps, missing path evidence, blocking gate decisions, attempts and failures, and oldest and latest successful reviews. Metrics have no workload or destination labels. Set `spec.gateConfigMap` to a local ConfigMap containing `gate.json` to monitor checks for required paths. Use a staleness threshold above the expected reconciliation interval.

Each alert rule filters on the scrape target's namespace and Service. Helm releases with the same name in different namespaces evaluate their own targets.

With monitoring enabled, the chart exposes the metrics through the `kubewiser-metrics` ClusterIP Service for a release named `kubewiser`. From a Pod that can reach the Service, fetch `/metrics` and check `kubewiser_review_sync_success`; a value of `1` means the last synchronization completed. Check the latest `NetworkReview` condition and generation to confirm that the intended review was processed. [In-cluster Service verification](platform-follow-up.md#clusterip-서비스-접근-검증)

### Operator metrics in Prometheus

The counters reset when the Operator process restarts. Use `increase` for counts over an interval. A completed evaluation can report a policy block, so the completed counter and the current blocking gauge describe separate outcomes. The evaluation timer covers ConfigMap reads and analysis after the request passes spec validation. It excludes the status update. An attempt that finds missing inputs contributes its elapsed time.

| Question | PromQL for the `demo` release target |
| --- | --- |
| How many evaluations finished in 15 minutes? | `increase(kubewiser_review_completed_total{namespace="demo",service="kubewiser-metrics"}[15m])` |
| How many reviews failed to execute in 15 minutes? | `increase(kubewiser_review_failures_total{namespace="demo",service="kubewiser-metrics"}[15m])` |
| How many required decisions are currently blocked? | `kubewiser_review_blocking_decisions{namespace="demo",service="kubewiser-metrics"}` |
| What was the average evaluation time over five minutes? | `rate(kubewiser_review_evaluation_duration_seconds_sum{namespace="demo",service="kubewiser-metrics"}[5m]) / rate(kubewiser_review_evaluation_duration_seconds_count{namespace="demo",service="kubewiser-metrics"}[5m])` |

The timer exports the sum and count in Prometheus summary format. The samples carry no project, PR, workload, or destination dimensions. [Prometheus duration queries](https://prometheus.io/docs/practices/histograms/#count-and-sum-of-observations)

Review the metrics and rules in the OpenShift Observe pages. For end-to-end acceptance, run the demo with a gate, confirm the metric and alert state, and verify delivery through the site's configured Alertmanager routing. Cluster administrators configure the receivers. The console and the CLI HTML report cover the initial workflow. A Console plugin is a future extension for repeated cross-run exploration.

For planned maintenance, scope an Alertmanager silence to the affected `namespace`, metrics `service`, and `alertname`. Verify that the alert is suppressed during the silence and that an alert still firing after the silence ends reaches the configured test receiver. When comparing delivery after a recovery, check whether that route’s receiver enables resolved notifications. [Alertmanager silences](https://prometheus.io/docs/alerting/latest/alertmanager/#silences)
