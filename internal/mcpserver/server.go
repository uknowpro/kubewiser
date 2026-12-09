// Package mcpserver exposes scoped inspection tools. File and cluster scope is fixed by the operator.
package mcpserver

import (
	"context"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uknowpro/kubewiser/internal/analyze"
	"github.com/uknowpro/kubewiser/internal/buildinfo"
	"github.com/uknowpro/kubewiser/internal/cluster"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/render"
	"github.com/uknowpro/kubewiser/internal/scan"
	"github.com/uknowpro/kubewiser/internal/workloadreview"
	"time"
)

type Config struct {
	Input, Snapshot, Chart, Values, Flows, Namespace, Profile string
	Cluster                                                   *cluster.Options
	ReviewTarget, ReviewTargetFlows                           string
	ReviewCapture, ReviewTargetCapture                        string
	ReviewProject, ReviewEnvironment, ReviewTargetEnvironment string
	ReviewPolicyInventory                                     bool
	DependencyReview                                          *workloadreview.Input
}
type Args struct {
	Target    string `json:"target_version" jsonschema:"Kubernetes target minor version from 1.16 through 1.37"`
	Recommend bool   `json:"recommend,omitempty"`
}
type UpgradeArgs struct {
	From string `json:"from_version"`
	To   string `json:"target_version"`
}
type MigrateArgs struct {
	From string `json:"from_provider"`
	To   string `json:"to_provider"`
}
type Empty struct{}

func New(path string) *mcp.Server { return NewConfigured(Config{Input: path, Namespace: "default"}) }
func NewConfigured(c Config) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "kubewiser", Version: buildinfo.Version}, nil)
	load := func(ctx context.Context) (manifest.Set, *cluster.Snapshot, error) {
		if c.Input != "" {
			set, err := manifest.Load(ctx, c.Input)
			return set, nil, err
		}
		if c.Snapshot != "" {
			snap, err := cluster.Read(c.Snapshot)
			if err != nil {
				return manifest.Set{}, nil, err
			}
			return manifest.Set{Resources: snap.Resources, Inputs: []manifest.Input{}}, &snap, nil
		}
		return manifest.Set{}, nil, fmt.Errorf("operator did not configure inputs")
	}
	snapshotGaps := func(snap *cluster.Snapshot) []string {
		if snap == nil {
			return nil
		}
		gaps := []string{"Snapshot fields are redacted; missing kinds and fields cannot establish compatibility"}
		for _, g := range snap.Gaps {
			gaps = append(gaps, g.Resource+": "+g.Reason)
		}
		return gaps
	}
	mcp.AddTool(s, tool("scan_files", "Offline pinned official-schema and API rule validation. No remote schema loading.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Args) (*mcp.CallToolResult, scan.Report, error) {
		set, snap, e := load(ctx)
		if e != nil {
			return nil, scan.Report{}, e
		}
		r, e := scan.Analyze(ctx, set, a.Target, a.Recommend)
		if snap != nil {
			r.SnapshotSource = snap.Source()
		}
		r.Unchecked = append(r.Unchecked, snapshotGaps(snap)...)
		return nil, r, e
	})
	mcp.AddTool(s, tool("scan_cgroup", "Compare current/target cgroups from the operator-fixed AKS profile and inspect supplied workload references; no node commands.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, analyze.Plan, error) {
		set, snap, e := load(ctx)
		if e != nil {
			return nil, analyze.Plan{}, e
		}
		var pools []analyze.CgroupPool
		target := ""
		if c.Profile != "" {
			p, e := analyze.ReadProfile(c.Profile)
			if e != nil {
				return nil, analyze.Plan{}, e
			}
			pools = p.CgroupPools
			target = p.To
		}
		r, e := analyze.Cgroups(set, pools, target)
		r.Unchecked = append(r.Unchecked, snapshotGaps(snap)...)
		return nil, r, e
	})
	mcp.AddTool(s, tool("scan_lifecycle", "Offline support lifecycle check using the pinned catalog and operator-fixed inputs/profile; no vendor calls.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, analyze.Plan, error) {
		set, snap, e := load(ctx)
		if e != nil {
			return nil, analyze.Plan{}, e
		}
		var p *analyze.ProjectProfile
		if c.Profile != "" {
			v, e := analyze.ReadProfile(c.Profile)
			if e != nil {
				return nil, analyze.Plan{}, e
			}
			p = &v
		}
		r, e := analyze.Lifecycle(set, p, time.Now().UTC())
		r.Unchecked = append(r.Unchecked, snapshotGaps(snap)...)
		return nil, r, e
	})
	mcp.AddTool(s, tool("plan_upgrade", "Offline version-step actions from the configured inputs; includes unchecked dependencies.", false), func(ctx context.Context, req *mcp.CallToolRequest, a UpgradeArgs) (*mcp.CallToolResult, analyze.Plan, error) {
		set, snap, e := load(ctx)
		if e != nil {
			return nil, analyze.Plan{}, e
		}
		r, e := analyze.Upgrade(ctx, set, a.From, a.To)
		if e == nil {
			analyze.AttachReadiness(&r, set, c.Namespace)
			analyze.BuildMatrix(&r)
		}
		r.Unchecked = append(r.Unchecked, snapshotGaps(snap)...)
		return nil, r, e
	})
	mcp.AddTool(s, tool("plan_migrate", "Offline EKS/AKS/GKE dependency checklist; no cloud calls, data movement or provisioning.", false), func(ctx context.Context, req *mcp.CallToolRequest, a MigrateArgs) (*mcp.CallToolResult, analyze.Plan, error) {
		set, snap, e := load(ctx)
		if e != nil {
			return nil, analyze.Plan{}, e
		}
		r, e := analyze.Migration(set, a.From, a.To)
		r.Unchecked = append(r.Unchecked, snapshotGaps(snap)...)
		return nil, r, e
	})
	mcp.AddTool(s, tool("scan_network", "Analyze configured exposure/policy isolation and operator-selected Hubble JSON; no active probes.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, network.Network, error) {
		set, snap, e := load(ctx)
		if e != nil {
			return nil, network.Network{}, e
		}
		r, e := network.NetworkScan(ctx, set, c.Flows, c.Namespace)
		if snap != nil {
			r.SnapshotSource = snap.Source()
		}
		r.Unchecked = append(r.Unchecked, snapshotGaps(snap)...)
		return nil, r, e
	})
	if c.DependencyReview != nil {
		current := *c.DependencyReview
		if current.SourceCode != nil {
			source := *current.SourceCode
			current.SourceCode = &source
		}
		mcp.AddTool(s, tool("scan_dependencies", "Discover dependencies from inputs fixed at server startup.", false),
			func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, network.EvaluatedEnvironment, error) {
				input, err := workloadreview.Load(ctx, "current", current)
				if err != nil {
					return nil, network.EvaluatedEnvironment{}, err
				}
				report, err := network.Inspect(ctx, input)
				return nil, report, err
			})
	}
	if c.ReviewTarget != "" {
		mcp.AddTool(s, tool("compare_network", "Compare operator-selected local current/target inputs and saved observations. No network calls.", false),
			func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, network.Comparison, error) {
				current := workloadreview.Input{Source: c.Input, Flows: c.Flows, FlowCapture: c.ReviewCapture, Namespace: c.Namespace, PolicyInventory: c.ReviewPolicyInventory,
					Project: c.ReviewProject, Environment: c.ReviewEnvironment}
				if current.Source == "" {
					current.Snapshot = c.Snapshot
				}
				before, err := workloadreview.Load(ctx, "current", current)
				if err != nil {
					return nil, network.Comparison{}, err
				}
				after, err := workloadreview.Load(ctx, "target", workloadreview.Input{Source: c.ReviewTarget,
					Flows: c.ReviewTargetFlows, FlowCapture: c.ReviewTargetCapture, Namespace: c.Namespace, PolicyInventory: c.ReviewPolicyInventory,
					Project: c.ReviewProject, Environment: c.ReviewTargetEnvironment})
				if err != nil {
					return nil, network.Comparison{}, err
				}
				result, err := network.CompareEnvironments(ctx, before, after, network.CompareOptions{})
				return nil, result, err
			})
	}
	if c.Input != "" {
		mcp.AddTool(s, tool("scan_cel", "Evaluate supplied CRD CEL rules locally with bounded cost. Optional old snapshot is operator-fixed; no admission or conversion calls.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, analyze.Plan, error) {
			set, e := manifest.Load(ctx, c.Input)
			if e != nil {
				return nil, analyze.Plan{}, e
			}
			var old []manifest.Resource
			if c.Snapshot != "" {
				snap, e := cluster.Read(c.Snapshot)
				if e != nil {
					return nil, analyze.Plan{}, e
				}
				old = snap.Resources
			}
			p, e := analyze.CELReview(ctx, set, old)
			if c.Snapshot != "" {
				p.Unchecked = append(p.Unchecked, "Old snapshot may be redacted or incomplete")
			}
			return nil, p, e
		})
	}
	if c.Profile != "" {
		mcp.AddTool(s, tool("plan_aks", "Offline AKS project review using operator-fixed profile and inputs. No Azure calls or writes.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, analyze.Plan, error) {
			set, snap, e := load(ctx)
			if e != nil {
				return nil, analyze.Plan{}, e
			}
			profile, e := analyze.ReadProfile(c.Profile)
			if e != nil {
				return nil, analyze.Plan{}, e
			}
			p, e := analyze.Project(ctx, set, profile)
			if e == nil {
				analyze.AttachReadiness(&p, set, c.Namespace)
				analyze.BuildMatrix(&p)
			}
			p.Unchecked = append(p.Unchecked, snapshotGaps(snap)...)
			return nil, p, e
		})
	}
	if c.Snapshot != "" && c.Input != "" {
		mcp.AddTool(s, tool("compare_drift", "Compare operator-selected desired files and snapshot; values omitted and redacted fields excluded.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, analyze.Diff, error) {
			set, _, e := load(ctx)
			if e != nil {
				return nil, analyze.Diff{}, e
			}
			snap, e := cluster.Read(c.Snapshot)
			if e != nil {
				return nil, analyze.Diff{}, e
			}
			r, e := analyze.Compare(set, snap, c.Namespace)
			return nil, r, e
		})
	}
	if c.Chart != "" {
		mcp.AddTool(s, tool("scan_helm", "Render the configured local chart with fixed values and no cluster or dependency downloads, then inspect.", false), func(ctx context.Context, req *mcp.CallToolRequest, a Args) (*mcp.CallToolResult, scan.Report, error) {
			rr, e := render.Render(ctx, render.Options{Chart: c.Chart, Values: c.Values, Release: "kubewiser", Namespace: c.Namespace, Target: a.Target})
			if e != nil {
				return nil, scan.Report{}, e
			}
			r, e := scan.Analyze(ctx, rr.Set, a.Target, a.Recommend)
			r.Unchecked = append(r.Unchecked, rr.Unchecked...)
			return nil, r, e
		})
	}
	if c.Cluster != nil {
		mcp.AddTool(s, tool("collect_cluster", "Explicitly enabled bounded GET-only collection of the operator-fixed context and namespace. Returns a redacted snapshot to the client.", true), func(ctx context.Context, req *mcp.CallToolRequest, a Empty) (*mcp.CallToolResult, cluster.Snapshot, error) {
			if c.Cluster.AllowExecAuth != "" {
				return nil, cluster.Snapshot{}, fmt.Errorf("MCP collection does not execute authentication plugins; use static credentials or collect explicitly with the CLI")
			}
			r, e := cluster.Collect(ctx, *c.Cluster)
			return nil, r, e
		})
	}
	return s
}
func Run(ctx context.Context, path string) error {
	return RunConfigured(ctx, Config{Input: path, Namespace: "default"})
}
func RunConfigured(ctx context.Context, c Config) error {
	if c.Cluster != nil && c.Cluster.AllowExecAuth != "" {
		return fmt.Errorf("MCP collection does not execute authentication plugins; use static credentials or collect explicitly with the CLI")
	}
	return NewConfigured(c).Run(ctx, &mcp.StdioTransport{})
}

// Hints describe handlers, not an authorization boundary. Explicit false
// pointers survive SDK JSON omitempty; tests verify tools/list wire output.
func tool(name, description string, openWorld bool) *mcp.Tool {
	destructive := false
	return &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: true, DestructiveHint: &destructive, IdempotentHint: true, OpenWorldHint: &openWorld,
	}}
}
