# Kubewiser operator

The optional operator compares saved manifests and Hubble records from ConfigMaps in its own namespace. It uses the same analysis as the CLI and updates the status subresource of a `NetworkReview`. Deploy a controller image built from `Dockerfile.operator`, or build `./cmd/kubewiser-operator` for your platform.

```sh
helm upgrade --install kubewiser ./charts/kubewiser -n demo --create-namespace \
  --set image.repository=REGISTRY/kubewiser-operator --set image.tag=VERSION
kubectl -n demo create configmap demo-current --from-file=manifest.yaml=docs/examples/network-migration/before.yaml \
  --from-file=flows.jsonl=docs/examples/network-migration/before.jsonl
kubectl -n demo create configmap demo-target --from-file=manifest.yaml=docs/examples/network-migration/after.yaml
```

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
  intervalSeconds: 300
```

Inspect the status with `kubectl -n demo get networkreview demo-app -o yaml`. Status reports the observed generation, input resource versions, last attempt, last successful calculation, counts and up to 20 summary rows. A Ready condition indicates the analysis ran. Consult the findings for the actual policy results. Use the same saved files with the CLI for full evidence and report export.

The service account lists review requests, gets ConfigMaps and updates review status in its own namespace. Supply non-secret saved evidence in a namespace with intentional access controls. The controller performs no network connectivity probes and creates no test workloads. Helm keeps the CRD on chart uninstall; follow normal cluster ownership procedures when retiring it.

## OpenShift monitoring

With User Workload Monitoring enabled, set `monitoring.enabled=true` for the namespaced Service and ServiceMonitor. Set `monitoring.alertsEnabled=true` for PrometheusRule resources. The controller reports aggregate review state, freshness and errors without workload or destination labels. Set `spec.gateConfigMap` to a local ConfigMap containing `gate.json` to monitor checks for required paths. Use a staleness threshold above the expected reconciliation interval.

Review the metrics and rules in the OpenShift Observe pages. For end-to-end acceptance, run the demo with a gate, confirm the metric and alert state, and verify delivery through the site's configured Alertmanager routing. This chart leaves notification receivers under cluster administration. The console and the CLI HTML report cover the initial workflow; a Console plugin is a future extension for repeated cross-run exploration.
