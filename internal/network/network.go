package network

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/uknowpro/kubewiser/internal/cluster"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

type Exposure struct {
	Resource string `json:"resource"`
	Type     string `json:"type"`
	Evidence string `json:"evidence"`
}
type Isolation struct {
	Resource string `json:"resource"`
	Ingress  bool   `json:"ingress_isolated_by_policy"`
	Egress   bool   `json:"egress_isolated_by_policy"`
}
type Flow struct {
	Protocol           string `json:"protocol,omitempty"`
	DestinationPort    int    `json:"destination_port,omitempty"`
	Direction          string `json:"direction,omitempty"`
	Association        string `json:"association,omitempty"`
	Source             string `json:"source"`
	Destination        string `json:"destination"`
	Verdict            string `json:"verdict"`
	Count              int    `json:"count"`
	TimestampedRecords int    `json:"timestamped_records,omitempty"`
	First              string `json:"first_observed"`
	Last               string `json:"last_observed"`
}
type Network struct {
	SnapshotSource        *cluster.SnapshotSource `json:"snapshot_source,omitempty"`
	FlowCoverage          *FlowCoverage           `json:"flow_coverage,omitempty"`
	ExporterEventsIgnored int                     `json:"exporter_events_ignored,omitempty"`
	Exposures             []Exposure              `json:"exposures"`
	Isolation             []Isolation             `json:"isolation"`
	Flows                 []Flow                  `json:"observed_flows"`
	Unchecked             []string                `json:"unchecked"`
}

func NetworkScan(ctx context.Context, set manifest.Set, flowFile, defaultNS string) (Network, error) {
	n := Network{Exposures: []Exposure{}, Isolation: []Isolation{}, Flows: []Flow{}, Unchecked: []string{"Policy isolation is not proof of packet filtering: CNI enforcement, allow rules, cloud firewalls, routing and DNS are not evaluated", "No probes, port scans or agents are started; no observed traffic does not mean unused or blocked"}}
	if len(set.Issues) > 0 {
		return n, fmt.Errorf("input parsing incomplete")
	}
	policies := []manifest.Resource{}
	for _, r := range set.Resources {
		kind := manifest.String(r.Object, "kind")
		if kind == "NetworkPolicy" {
			if manifest.String(r.Object, "apiVersion") == "networking.k8s.io/v1" {
				policies = append(policies, r)
			} else {
				n.Unchecked = append(n.Unchecked, "CNI-specific NetworkPolicy semantics are not evaluated")
			}
		}
		if kind == "Ingress" {
			n.Exposures = append(n.Exposures, Exposure{r.ID(), "Ingress", "configured route, not reachability tested"})
		}
		if kind == "Service" {
			t := manifest.String(manifest.Map(r.Object["spec"]), "type")
			if t == "LoadBalancer" || t == "NodePort" {
				n.Exposures = append(n.Exposures, Exposure{r.ID(), t, "configured exposure, not reachability tested"})
			}
		}
	}
	namespace := func(m map[string]any) string {
		s := manifest.String(manifest.Map(m["metadata"]), "namespace")
		if s == "" {
			s = defaultNS
		}
		return s
	}
	for _, r := range set.Resources {
		if e := ctx.Err(); e != nil {
			return n, e
		}
		spec, _ := scan.PodSpec(r)
		if spec == nil {
			continue
		}
		meta := manifest.Map(r.Object["metadata"])
		switch manifest.String(r.Object, "kind") {
		case "CronJob":
			meta = manifest.Map(manifest.At(r.Object, "spec", "jobTemplate", "spec", "template", "metadata"))
		case "Pod":
		default:
			meta = manifest.Map(manifest.At(r.Object, "spec", "template", "metadata"))
		}
		ls := labels.Set{}
		for k, v := range manifest.Map(meta["labels"]) {
			if s, ok := v.(string); ok {
				ls[k] = s
			}
		}
		row := Isolation{Resource: r.ID()}
		for _, p := range policies {
			if namespace(p.Object) != namespace(r.Object) {
				continue
			}
			ps := manifest.Map(p.Object["spec"])
			if _, ok := ps["podSelector"].(map[string]any); !ok {
				return n, fmt.Errorf("NetworkPolicy podSelector must be an object")
			}
			b, _ := json.Marshal(ps["podSelector"])
			var sel metav1.LabelSelector
			if e := json.Unmarshal(b, &sel); e != nil {
				return n, fmt.Errorf("invalid NetworkPolicy selector")
			}
			selector, e := metav1.LabelSelectorAsSelector(&sel)
			if e != nil {
				return n, fmt.Errorf("invalid NetworkPolicy selector")
			}
			if !selector.Matches(ls) {
				continue
			}
			types := manifest.Slice(ps["policyTypes"])
			if len(types) == 0 {
				row.Ingress = true
				if len(manifest.Slice(ps["egress"])) > 0 {
					row.Egress = true
				}
			} else {
				for _, t := range types {
					if t == "Ingress" {
						row.Ingress = true
					}
					if t == "Egress" {
						row.Egress = true
					}
				}
			}
		}
		n.Isolation = append(n.Isolation, row)
	}
	if flowFile != "" {
		capture, err := readFlows(ctx, flowFile, false)
		if err != nil {
			return n, err
		}
		n.Flows, n.FlowCoverage = capture.flows, capture.coverage
		n.ExporterEventsIgnored = capture.counts.ExporterEventsIgnored
		if capture.coverage != nil {
			n.Unchecked = append(n.Unchecked, capture.coverage.notice())
		}
	}
	return n, nil
}
