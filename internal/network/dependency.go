package network

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/uknowpro/kubewiser/internal/cluster"
)

const DependencyReportVersion = "v1"

type Workload struct {
	Group     string `json:"group,omitempty"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func (w Workload) ID() string {
	return strings.Join([]string{w.Group, w.Kind, w.Namespace, w.Name}, "/")
}

const (
	ServiceEndpoint = "service"
	HostEndpoint    = "host"
	IPEndpoint      = "ip"
	PodEndpoint     = "pod"
)

type Endpoint struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Port      int    `json:"port"`
	Protocol  string `json:"protocol"`
}

type Evidence struct {
	Kind           string `json:"kind"`
	Resource       string `json:"resource,omitempty"`
	Container      string `json:"container,omitempty"`
	Key            string `json:"key,omitempty"`
	EnvironmentKey string `json:"environment_key,omitempty"`
	File           string `json:"file,omitempty"`
	Line           int    `json:"line,omitempty"`
	Field          string `json:"field,omitempty"`
	Scheme         string `json:"scheme,omitempty"`
	PortSource     string `json:"port_source,omitempty"`
}

type UnresolvedDestination struct {
	Workload Workload `json:"workload"`
	Evidence Evidence `json:"declaration_evidence"`
	Reason   string   `json:"reason"`
}

type Dependency struct {
	Workload     Workload   `json:"workload"`
	Destination  Endpoint   `json:"destination"`
	Evidence     []Evidence `json:"declaration_evidence"`
	Observations []Flow     `json:"observations"`
}

type dependencyKey struct {
	Workload    Workload
	Destination Endpoint
}

func (d Dependency) key() dependencyKey { return dependencyKey{d.Workload, d.Destination} }

type InputScope struct {
	Project            string                    `json:"project,omitempty"`
	Environment        string                    `json:"environment"`
	InputKind          string                    `json:"input_kind"`
	SnapshotSource     *cluster.SnapshotSource   `json:"snapshot_source,omitempty"`
	Namespace          string                    `json:"namespace,omitempty"`
	PoliciesKnown      bool                      `json:"policy_inventory_complete"`
	FlowSupplied       bool                      `json:"flow_input_supplied"`
	FlowCapture        *FlowCaptureScope         `json:"flow_capture_scope,omitempty"`
	SnapshotFlowWindow CaptureWindowRelation     `json:"snapshot_flow_window_relation,omitempty"`
	FlowCoverage       *FlowCoverage             `json:"flow_coverage,omitempty"`
	FlowRecords        *FlowRecordCounts         `json:"flow_record_counts,omitempty"`
	PolicyCoverage     *PolicyEvaluationCoverage `json:"policy_evaluation_coverage,omitempty"`
	FirstObserved      string                    `json:"first_observed,omitempty"`
	LastObserved       string                    `json:"last_observed,omitempty"`
	CoverageIssues     []string                  `json:"coverage_issues"`
}

func (s InputScope) ValidateIdentity() error {
	for _, item := range [][2]string{{"project", s.Project}, {"environment", s.Environment}} {
		if item[1] != strings.TrimSpace(item[1]) || strings.IndexFunc(item[1], func(r rune) bool { return !unicode.IsGraphic(r) }) >= 0 {
			return fmt.Errorf("%s label must be single-line printable text with no surrounding whitespace", item[0])
		}
	}
	return nil
}

type Discovery struct {
	Version         string                  `json:"schema_version"`
	Scope           InputScope              `json:"scope"`
	Dependencies    []Dependency            `json:"dependencies"`
	Unresolved      []UnresolvedDestination `json:"unresolved_destinations,omitempty"`
	UnassignedFlows int                     `json:"unassigned_flow_groups,omitempty"`
	Unchecked       []string                `json:"unchecked"`
}

func newDiscovery(scope InputScope) Discovery {
	if scope.CoverageIssues == nil {
		scope.CoverageIssues = []string{}
	}
	return Discovery{
		Version: DependencyReportVersion, Scope: scope,
		Dependencies: []Dependency{}, Unchecked: []string{},
	}
}

func sortedDependencies(deps map[dependencyKey]*Dependency) []Dependency {
	out := make([]Dependency, 0, len(deps))
	for _, d := range deps {
		if d.Evidence == nil {
			d.Evidence = []Evidence{}
		}
		if d.Observations == nil {
			d.Observations = []Flow{}
		}
		slices.SortFunc(d.Evidence, evidenceOrder)
		d.Evidence = slices.Compact(d.Evidence)
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b Dependency) int { return dependencyOrder(a.key(), b.key()) })
	return out
}

func dependencyOrder(a, b dependencyKey) int {
	x, y := a.Destination, b.Destination
	return cmp.Or(
		cmp.Compare(a.Workload.ID(), b.Workload.ID()),
		cmp.Compare(x.Kind, y.Kind), cmp.Compare(x.Namespace, y.Namespace),
		cmp.Compare(x.Name, y.Name), cmp.Compare(x.Port, y.Port), cmp.Compare(x.Protocol, y.Protocol),
	)
}

func evidenceOrder(a, b Evidence) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Resource, b.Resource),
		cmp.Compare(a.Container, b.Container), cmp.Compare(a.Key, b.Key), cmp.Compare(a.EnvironmentKey, b.EnvironmentKey),
		cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Field, b.Field),
		cmp.Compare(a.Scheme, b.Scheme), cmp.Compare(a.PortSource, b.PortSource))
}

func sortUnresolvedDestinations(items []UnresolvedDestination) {
	slices.SortFunc(items, func(a, b UnresolvedDestination) int {
		return cmp.Or(cmp.Compare(a.Workload.ID(), b.Workload.ID()), evidenceOrder(a.Evidence, b.Evidence), cmp.Compare(a.Reason, b.Reason))
	})
}
