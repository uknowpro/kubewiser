# Kubewiser workload assurance implementation

The CLI evaluates supplied Kubernetes and OpenShift inputs offline. CRI-O and containerd identify target environments. Optional cluster integrations reuse the same analysis and the cluster's monitoring stack.

## Delivery stages

| Stage | Backlog | Deliverable and verification |
| --- | --- | --- |
| 1 | 001–010 | Move reusable network analysis into its own package and verify existing CLI and MCP contracts. |
| 2 | 011–020 | Add versioned dependency, evidence and environment models with deterministic identity and ordering. |
| 3 | 021–030 | Discover dependencies from workload configuration and rendered manifests. Verify address parsing and redaction. |
| 4 | 031–040 | Associate bounded, saved Hubble records with workloads and dependencies. Verify unresolved and partial evidence. |
| 5 | 041–050 | Evaluate network intent by environment and Service backend. Preserve coverage gaps. |
| 6 | 051–060 | Match dependencies across environments and report transitions and ambiguous mappings. |
| 7 | 061–070 | Expose the comparison through the CLI, upgrade review and the `demo-app` example. |
| 8 | 071–080 | Connect runtime inventory, Dockerfile and OCI evidence with explicit source and target environments. |
| 9 | 081–090 | Review OpenShift Routes, SCC constraints and migration inputs. |
| 10 | 091–100 | Add opt-in CI findings gates, scoped exceptions and offline operation examples. |
| 11 | 101–110 | Add an operator for repeated review requests, with scoped input and a shared evaluator. |
| 12 | 111–120 | Integrate optional OpenShift user-workload monitoring for operator health and findings. |
| 13 | 121–130 | Add shutdown rehearsal and storage portability evidence to workload reviews. |
| 14 | 131–140 | Review supported source and change-impact inputs, verify CLI/MCP parity and prepare the single final release. |

Each stage is tracked by one commit. The release workflow runs once, from the final reviewed commit. Checks that require a live OpenShift environment have separate results from local tests and synthetic fixtures.

## First milestone

`demo-app` has an internal API dependency that becomes denied by the supplied target policy, an external service that requires target evidence, and an internal cache that remains allowed by the supplied policy. The report preserves the reason and next action for each dependency.
