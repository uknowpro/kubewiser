// Package cli implements both kubewiser and kubewise commands.
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/uknowpro/kubewiser/internal/analyze"
	"github.com/uknowpro/kubewiser/internal/buildinfo"
	"github.com/uknowpro/kubewiser/internal/cluster"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/mcpserver"
	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/render"
	"github.com/uknowpro/kubewiser/internal/scan"
	"github.com/uknowpro/kubewiser/internal/schema"
	"github.com/uknowpro/kubewiser/internal/workloadreview"
	"io"
	"runtime"
	"strings"
	"time"
)

const help = `Commands: kubewiser or kubewise
  --version
  versions [--format json|markdown|html] [--lang en|ko]
  scan files --target-version VERSION [--recommend] PATH
  scan cel --source PATH [--snapshot OLD_SNAPSHOT]
  scan helm --target-version VERSION --release NAME --namespace NS [--values FILE] CHART
  scan snapshot --target-version VERSION SNAPSHOT
  scan network [--flows HUBBLE.jsonl] [--namespace NS] PATH
  scan network --snapshot FILE [--flows HUBBLE.jsonl]
  scan dependencies --source PATH [--flows HUBBLE.jsonl] [--policy-inventory] [--redact-addresses]
  compare network --before-source PATH --after-source PATH [--before-flows HUBBLE.jsonl] [--before-flow-capture JSON] [--redact-addresses]
  review --help
  scan path --source PATH --source-pod NS/NAME --destination-pod NS/NAME --port PORT [--protocol TCP]
  scan cgroup [--source PATH] [--dockerfile FILE] [--cgroup-evidence FILE] [--target-version VERSION]
  scan lifecycle --source PATH [--profile FILE] [--format html]
  collect --kubeconfig FILE --context NAME --namespace NS [--cluster-id ID] --output snapshot.json
  diff --source PATH --snapshot FILE [--namespace NS]
  diff --chart DIR --target-version VERSION --release NAME --snapshot FILE [--values FILE]
  plan upgrade --source PATH --from VERSION --to VERSION [--after PATH] [--cgroup-evidence FILE] [--dockerfile FILE]
  plan upgrade --snapshot FILE --from VERSION --to VERSION
  plan migrate --source PATH --from eks --to aks
  plan aks --source PATH --profile project.json [--after PATH] [--platform-evidence FILE] [--dockerfile FILE]
  generate --profile project.json --output NEW_DIRECTORY
  mcp --input PATH [--snapshot FILE] [--chart DIR] [--values FILE] [--flows FILE]
  mcp --input PATH --dependency-review [--go-source PATH --go-workload ID] [--policy-inventory]
  mcp --input PATH --review-target PATH [--review-target-flows FILE] [--review-policy-inventory]
Use --format json|text|markdown|html (default json); flags precede positional paths.
Readable scan/plan/diff reports support --lang en|ko (default en).
All analysis is offline except explicitly requested collect. No automatic downloads or apply.`

func Run(args []string, out, errOut io.Writer) int {
	return RunContext(context.Background(), args, out, errOut)
}
func RunContext(ctx context.Context, args []string, out, errOut io.Writer) int {
	fail := func(e error) int { fmt.Fprintln(errOut, e); return 2 }
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Fprintf(out, "kubewiser %s (commit %s; %s/%s)\n", buildinfo.Version, buildinfo.Commit, runtime.GOOS, runtime.GOARCH)
		return 0
	}
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "help")) {
		fmt.Fprintln(out, help)
		return 0
	}
	if args[0] == "versions" {
		flags := flag.NewFlagSet("versions", flag.ContinueOnError)
		flags.SetOutput(errOut)
		format := flags.String("format", "json", "json, markdown or html")
		lang := flags.String("lang", "en", "en or ko for readable reports")
		if e := flags.Parse(args[1:]); e != nil {
			return 2
		}
		if (*lang != "en" && *lang != "ko") || flags.NArg() != 0 || (*format != "json" && *format != "markdown" && *format != "html") {
			return fail(fmt.Errorf("versions accepts --format json|markdown|html"))
		}
		return emit(out, errOut, schema.Sources(), *format, 0, *lang)
	}
	cmd := args[0]
	if cmd == "review" {
		return runReviewBundle(ctx, args[1:], out, errOut)
	}
	if len(args) >= 2 {
		if cmd == "scan" && args[1] == "dependencies" {
			return runNetworkReview(ctx, args[2:], false, out, errOut)
		}
		if cmd == "compare" && args[1] == "network" {
			return runNetworkReview(ctx, args[2:], true, out, errOut)
		}
	}
	restArgs := args[1:]
	sub := ""
	if cmd == "scan" || cmd == "plan" {
		if len(restArgs) == 0 {
			return fail(fmt.Errorf("subcommand required"))
		}
		sub = restArgs[0]
		restArgs = restArgs[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(errOut)
	format := fs.String("format", "json", "json, text, markdown or html")
	lang := fs.String("lang", "en", "en or ko for readable reports; JSON unchanged")
	target := fs.String("target-version", "", "target Kubernetes version")
	sourcePod := fs.String("source-pod", "", "source namespace/pod")
	destinationService := fs.String("destination-service", "", "destination namespace/service")
	destinationPod := fs.String("destination-pod", "", "destination namespace/pod")
	port := fs.Int("port", 0, "destination port")
	protocol := fs.String("protocol", "TCP", "TCP, UDP or SCTP")
	crdDefaults := fs.Bool("crd-defaults", false, "normalize local CRD defaults during diff")
	crdConversion := fs.Bool("crd-conversion", false, "simulate local CRD strategy None conversion during diff")
	after := fs.String("after", "", "optional proposed manifest path for plan upgrade/aks comparison")
	networkReview := fs.Bool("network-review", false, "include dependency comparison in an upgrade plan with --after")
	networkInventory := fs.Bool("network-policy-inventory", false, "assert both supplied environments cover relevant NetworkPolicies")
	afterFlows := fs.String("after-flows", "", "saved Hubble JSONL from the target environment")
	flowCapture := fs.String("flow-capture", "", "JSON scope for saved Hubble flows")
	afterFlowCapture := fs.String("after-flow-capture", "", "JSON scope for saved target Hubble flows in plan upgrade")
	runtimeReview := fs.Bool("runtime-review", false, "compare supplied Node and workload runtime inventory")
	runtimeEvidence := fs.String("runtime-evidence", "", "local image, cgroup and rehearsal evidence JSON")
	platformEvidence := fs.String("platform-evidence", "", "local distribution, feature, Route and SCC evidence JSON")
	assuranceEvidence := fs.String("assurance-evidence", "", "local shutdown and storage rehearsal evidence JSON")
	impactEvidence := fs.String("impact-evidence", "", "local change-impact evidence and optional Terraform Service mappings")
	reviewTarget := fs.String("review-target", "", "operator-selected target manifests for MCP compare_network")
	reviewTargetFlows := fs.String("review-target-flows", "", "operator-selected target Hubble JSONL for MCP compare_network")
	reviewTargetCapture := fs.String("review-target-flow-capture", "", "operator-selected JSON scope for target Hubble flows")
	reviewPolicyInventory := fs.Bool("review-policy-inventory", false, "assert complete policy inventories for MCP compare_network")
	dockerfile := fs.String("dockerfile", "", "local Dockerfile for offline cgroup v2 application hints")
	cgroupEvidence := fs.String("cgroup-evidence", "", "local JSON current/target node-pool cgroup evidence")
	profile := fs.String("profile", "", "local AKS project profile JSON")
	source := fs.String("source", "", "desired manifest path")
	snapshot := fs.String("snapshot", "", "snapshot file")
	ns := fs.String("namespace", "default", "namespace")
	recommend := fs.Bool("recommend", false, "include conditional recommendations")
	chart := fs.String("chart", "", "local chart directory")
	values := fs.String("values", "", "local Helm values file")
	release := fs.String("release", "kubewiser", "Helm release name")
	apis := fs.String("api-versions", "", "comma-separated Helm capabilities override")
	flows := fs.String("flows", "", "local Hubble JSON lines")
	from := fs.String("from", "", "source version/provider")
	to := fs.String("to", "", "target version/provider")
	input := fs.String("input", "", "operator-selected MCP files")
	kubeconfig := fs.String("kubeconfig", "", "explicit kubeconfig file")
	kubecontext := fs.String("context", "", "explicit cluster context")
	clusterID := fs.String("cluster-id", "", "approved inventory ID for the collected cluster")
	output := fs.String("output", "", "new output snapshot file")
	includeCluster := fs.Bool("include-cluster-resources", false, "include Nodes and StorageClasses")
	qps := fs.Float64("qps", 2, "GET requests per second, maximum 10")
	max := fs.Int("max-items", 5000, "maximum snapshot resources")
	timeout := fs.Duration("timeout", 2*time.Minute, "overall collection deadline")
	allowExec := fs.String("allow-exec-auth", "", "explicit absolute authentication executable; may contact identity services")
	allowCluster := fs.Bool("allow-cluster", false, "explicitly enable scoped MCP collection")
	var dependencyReview, dependencyInventory bool
	var dependencySource *network.GoSourceInput
	var reviewProject, reviewEnvironment, reviewTargetEnvironment string
	if cmd == "mcp" {
		fs.BoolVar(&dependencyReview, "dependency-review", false, "enable scoped MCP dependency discovery")
		fs.BoolVar(&dependencyInventory, "policy-inventory", false, "assert supplied policies cover both endpoints for dependency discovery")
		dependencySource = goSourceFlags(fs)
		fs.StringVar(&reviewProject, "project", "", "stable project identifier for MCP network reports")
		fs.StringVar(&reviewEnvironment, "environment", "", "stable label for the current MCP environment")
		fs.StringVar(&reviewTargetEnvironment, "review-target-environment", "", "stable label for the target MCP environment")
	}
	if e := fs.Parse(restArgs); e != nil {
		return 2
	}
	if *dockerfile != "" && !((cmd == "scan" && sub == "cgroup") || (cmd == "plan" && (sub == "upgrade" || sub == "aks"))) {
		return fail(fmt.Errorf("--dockerfile requires scan cgroup, plan upgrade or plan aks"))
	}
	if *after != "" && !(cmd == "plan" && (sub == "upgrade" || sub == "aks")) {
		return fail(fmt.Errorf("--after requires plan upgrade or plan aks"))
	}
	upgradeNetwork := cmd == "plan" && sub == "upgrade" && *networkReview && *after != ""
	if (*networkReview || *networkInventory || *afterFlows != "" || *afterFlowCapture != "") && !upgradeNetwork {
		return fail(fmt.Errorf("network comparison options require plan upgrade --network-review --after"))
	}
	if (*runtimeReview || *runtimeEvidence != "") && !(cmd == "plan" && sub == "upgrade" && *after != "") {
		return fail(fmt.Errorf("runtime review requires plan upgrade --after"))
	}
	if *platformEvidence != "" && !(cmd == "plan" && (sub == "upgrade" || sub == "aks") && *after != "") {
		return fail(fmt.Errorf("platform review requires plan upgrade or plan aks with --after"))
	}
	if *assuranceEvidence != "" && !(cmd == "plan" && sub == "upgrade" && *after != "") {
		return fail(fmt.Errorf("shutdown and storage review requires plan upgrade --after"))
	}
	if *impactEvidence != "" && !(cmd == "plan" && sub == "upgrade" && *networkReview && *after != "") {
		return fail(fmt.Errorf("change-impact review requires plan upgrade --network-review --after"))
	}
	if (*reviewTarget != "" || *reviewTargetFlows != "" || *reviewTargetCapture != "" || *reviewPolicyInventory || reviewTargetEnvironment != "") &&
		!(cmd == "mcp" && *reviewTarget != "") {
		return fail(fmt.Errorf("scoped MCP comparison options require mcp --review-target"))
	}
	if *flowCapture != "" && !upgradeNetwork && !(cmd == "mcp" && (dependencyReview || *reviewTarget != "")) {
		return fail(fmt.Errorf("--flow-capture requires plan upgrade --network-review --after or a scoped MCP dependency or comparison tool"))
	}
	if *flowCapture != "" && *flows == "" || *afterFlowCapture != "" && *afterFlows == "" || *reviewTargetCapture != "" && *reviewTargetFlows == "" {
		return fail(fmt.Errorf("Hubble capture scope requires saved flows for the same environment"))
	}
	if *cgroupEvidence != "" && !((cmd == "scan" && sub == "cgroup") || (cmd == "plan" && sub == "upgrade")) {
		return fail(fmt.Errorf("--cgroup-evidence is supported by scan cgroup and plan upgrade; use cgroup_pools in AKS profiles"))
	}
	if *format != "json" && *format != "text" && *format != "markdown" && *format != "html" {
		return fail(fmt.Errorf("format must be json, text, markdown or html"))
	}
	if *lang != "en" && *lang != "ko" {
		return fail(fmt.Errorf("lang must be en or ko"))
	}
	if *clusterID != "" && !(cmd == "collect" || cmd == "mcp" && *allowCluster) {
		return fail(fmt.Errorf("--cluster-id requires collect or mcp --allow-cluster"))
	}
	collection := cluster.Options{ClusterID: *clusterID, AllowExecAuth: *allowExec, Kubeconfig: *kubeconfig, Context: *kubecontext, Namespace: *ns, IncludeCluster: *includeCluster, QPS: *qps, MaxItems: *max, Timeout: *timeout}
	renderOpts := func() render.Options {
		a := []string{}
		if *apis != "" {
			a = strings.Split(*apis, ",")
		}
		return render.Options{Chart: *chart, Values: *values, Release: *release, Namespace: *ns, Target: *target, APIVersions: a}
	}
	load := func() (manifest.Set, *cluster.Snapshot, error) {
		if (*source == "") == (*snapshot == "") {
			return manifest.Set{}, nil, fmt.Errorf("provide exactly one of --source or --snapshot")
		}
		if *source != "" {
			set, err := manifest.Load(ctx, *source)
			return set, nil, err
		}
		s, err := cluster.Read(*snapshot)
		return manifest.Set{Resources: s.Resources}, &s, err
	}
	switch cmd {
	case "generate":
		if fs.NArg() != 0 || *profile == "" || *output == "" {
			return fail(fmt.Errorf("generate requires --profile and a new --output directory"))
		}
		p, e := analyze.ReadProfile(*profile)
		if e != nil {
			return fail(e)
		}
		files, e := analyze.Generate(p, *output)
		if e != nil {
			return fail(e)
		}
		return emit(out, errOut, map[string]any{"status": "review_drafts", "output": *output, "files": files, "unchecked": []string{"Drafts require review; no infrastructure commands executed"}}, *format, 0, *lang)
	case "scan":
		if sub == "cgroup" {
			if fs.NArg() != 0 {
				return fail(fmt.Errorf("scan cgroup uses --source or --snapshot"))
			}
			var set manifest.Set
			var e error
			if *source != "" || *snapshot != "" || *dockerfile == "" {
				set, _, e = load()
			}
			if e != nil {
				return fail(e)
			}
			var pools []analyze.CgroupPool
			if *cgroupEvidence != "" {
				pools, e = analyze.ReadCgroups(*cgroupEvidence)
				if e != nil {
					return fail(e)
				}
			}
			p, e := analyze.Cgroups(set, pools, *target)
			if e != nil {
				return fail(e)
			}
			if e = analyze.AttachDockerfiles(ctx, &p, *source, *dockerfile); e != nil {
				return fail(e)
			}
			p.Matrix = append(p.Matrix, p.ApplicationSources...)
			code := 0
			if len(p.Actions) > 0 {
				code = 1
			}
			return emit(out, errOut, p, *format, code, *lang)
		}
		if sub == "lifecycle" {
			if fs.NArg() != 0 {
				return fail(fmt.Errorf("scan lifecycle uses --source or --snapshot"))
			}
			set, _, e := load()
			if e != nil {
				return fail(e)
			}
			var project *analyze.ProjectProfile
			if *profile != "" {
				v, e := analyze.ReadProfile(*profile)
				if e != nil {
					return fail(e)
				}
				project = &v
			}
			p, e := analyze.Lifecycle(set, project, time.Now().UTC())
			if e != nil {
				return fail(e)
			}
			code := 0
			if len(p.Actions) > 0 {
				code = 1
			}
			return emit(out, errOut, p, *format, code, *lang)
		}
		if sub == "cel" {
			if *source == "" || fs.NArg() != 0 {
				return fail(fmt.Errorf("scan cel requires --source and optional --snapshot old values"))
			}
			set, e := manifest.Load(ctx, *source)
			if e != nil {
				return fail(e)
			}
			var old []manifest.Resource
			if *snapshot != "" {
				snap, e := cluster.Read(*snapshot)
				if e != nil {
					return fail(e)
				}
				old = snap.Resources
			}
			p, e := analyze.CELReview(ctx, set, old)
			if e != nil {
				return fail(e)
			}
			if *snapshot != "" {
				p.Unchecked = append(p.Unchecked, "Old snapshot may be redacted or incomplete; missing values do not establish transition compatibility")
			}
			code := 0
			if len(p.Actions) > 0 {
				code = 1
			}
			return emit(out, errOut, p, *format, code, *lang)
		}
		if sub == "path" {
			if fs.NArg() != 0 {
				return fail(fmt.Errorf("scan path uses --source or --snapshot"))
			}
			set, _, e := load()
			if e != nil {
				return fail(e)
			}
			if *destinationService != "" {
				if *destinationPod != "" {
					return fail(fmt.Errorf("choose destination-pod or destination-service"))
				}
				r, e := network.NetworkServicePath(ctx, set, *sourcePod, *destinationService, *protocol, *port)
				if e != nil {
					return fail(e)
				}
				if *flows != "" {
					observations, e := network.NetworkScan(ctx, set, *flows, *ns)
					if e != nil {
						return fail(e)
					}
					for i := range r.Paths {
						network.AttachFlowEvidence(&r.Paths[i], observations.Flows)
					}
				}

				if *snapshot != "" {
					r.Unchecked = append(r.Unchecked, "Snapshot coverage and redaction may omit policy/endpoint evidence")
				}
				return emit(out, errOut, r, *format, 0, *lang)
			}
			r, e := network.NetworkPath(ctx, set, *sourcePod, *destinationPod, *protocol, *port)
			if e != nil {
				return fail(e)
			}
			if *flows != "" {
				observations, e := network.NetworkScan(ctx, set, *flows, *ns)
				if e != nil {
					return fail(e)
				}
				network.AttachFlowEvidence(&r, observations.Flows)
			}

			if *snapshot != "" {
				snap, e := cluster.Read(*snapshot)
				if e != nil {
					return fail(e)
				}
				for _, g := range snap.Gaps {
					r.Unchecked = append(r.Unchecked, g.Resource+": "+g.Reason)
				}
			}
			return emit(out, errOut, r, *format, 0, *lang)
		}
		if sub == "network" {
			if fs.NArg() > 1 || (fs.NArg() == 0 && *snapshot == "") || (fs.NArg() == 1 && *snapshot != "") {
				return fail(fmt.Errorf("network requires one path or --snapshot"))
			}
		} else if fs.NArg() != 1 {
			return fail(fmt.Errorf("one input path required"))
		}
		switch sub {
		case "files":
			r, e := scan.ScanContext(ctx, fs.Arg(0), *target, *recommend)
			if e != nil {
				return fail(e)
			}
			code := 0
			if len(r.Findings) > 0 {
				code = 1
			}
			return emit(out, errOut, r, *format, code, *lang)
		case "snapshot":
			snap, e := cluster.Read(fs.Arg(0))
			if e != nil {
				return fail(e)
			}
			r, e := scan.Analyze(ctx, manifest.Set{Resources: snap.Resources}, *target, *recommend)
			if e != nil {
				return fail(e)
			}
			for _, g := range snap.Gaps {
				r.Unchecked = append(r.Unchecked, g.Resource+": "+g.Reason)
			}
			r.SnapshotSource = snap.Source()
			r.Unchecked = append(r.Unchecked, "Redacted fields may not be schema-validated")
			code := 0
			if len(r.Findings) > 0 {
				code = 1
			}
			return emit(out, errOut, r, *format, code, *lang)
		case "helm":
			*chart = fs.Arg(0)
			rr, e := render.Render(ctx, renderOpts())
			if e != nil {
				return fail(e)
			}
			r, e := scan.Analyze(ctx, rr.Set, *target, *recommend)
			if e != nil {
				return fail(e)
			}
			r.Unchecked = append(r.Unchecked, rr.Unchecked...)
			code := 0
			if len(r.Findings) > 0 {
				code = 1
			}
			return emit(out, errOut, map[string]any{"render": rr.Metadata(), "report": r}, *format, code, *lang)
		case "network":
			var set manifest.Set
			var e error
			var gaps []cluster.Gap
			var snapshotSource *cluster.SnapshotSource
			if *snapshot != "" {
				snap, err := cluster.Read(*snapshot)
				if err != nil {
					return fail(err)
				}
				set = manifest.Set{Resources: snap.Resources}
				gaps = snap.Gaps
				snapshotSource = snap.Source()
				explicit := false
				fs.Visit(func(f *flag.Flag) {
					if f.Name == "namespace" {
						explicit = true
					}
				})
				if !explicit {
					*ns = snap.Namespace
				}
			} else {
				set, e = manifest.Load(ctx, fs.Arg(0))
				if e != nil {
					return fail(e)
				}
			}
			r, e := network.NetworkScan(ctx, set, *flows, *ns)
			if e != nil {
				return fail(e)
			}
			r.SnapshotSource = snapshotSource
			for _, g := range gaps {
				r.Unchecked = append(r.Unchecked, g.Resource+": "+g.Reason)
			}
			return emit(out, errOut, r, *format, 0, *lang)
		default:
			return fail(fmt.Errorf("unknown scan subcommand"))
		}
	case "collect":
		if fs.NArg() != 0 || *output == "" || *kubecontext == "" || *kubeconfig == "" {
			return fail(fmt.Errorf("collect requires --kubeconfig --context --namespace --output"))
		}
		explicitNS := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "namespace" {
				explicitNS = true
			}
		})
		if !explicitNS {
			return fail(fmt.Errorf("collect requires an explicit --namespace"))
		}
		s, e := cluster.Collect(ctx, collection)
		if e != nil {
			return fail(e)
		}
		snapshotSource, e := cluster.Write(*output, s)
		if e != nil {
			return fail(e)
		}
		return emit(out, errOut, map[string]any{"output": *output, "resources": len(s.Resources), "requests": s.Requests,
			"gaps": s.Gaps, "redacted_fields": len(s.Redacted), "snapshot_source": snapshotSource}, *format, 0, *lang)
	case "diff":
		if fs.NArg() != 0 || *snapshot == "" || ((*source == "") == (*chart == "")) {
			return fail(fmt.Errorf("diff requires --snapshot and exactly one of --source or --chart"))
		}
		snap, e := cluster.Read(*snapshot)
		if e != nil {
			return fail(e)
		}
		explicitNS := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "namespace" {
				explicitNS = true
			}
		})
		if !explicitNS {
			*ns = snap.Namespace
		}
		var set manifest.Set
		var rendered *render.Result
		if *chart != "" {
			rr, e := render.Render(ctx, renderOpts())
			if e != nil {
				return fail(e)
			}
			set = rr.Set
			rendered = &rr
		} else {
			set, e = manifest.Load(ctx, *source)
			if e != nil {
				return fail(e)
			}
		}
		d, e := analyze.CompareWithOptions(set, snap, *ns, analyze.DiffOptions{CRDDefaults: *crdDefaults, CRDConversion: *crdConversion})
		if e != nil {
			return fail(e)
		}
		code := 0
		if rendered != nil {
			d.Render = rendered.Metadata()
			d.Unchecked = append(d.Unchecked, rendered.Unchecked...)
		}
		if len(d.Changes) > 0 {
			code = 1
		}
		return emit(out, errOut, d, *format, code, *lang)
	case "plan":
		if fs.NArg() != 0 {
			return fail(fmt.Errorf("unexpected positional arguments"))
		}
		set, saved, e := load()
		if e != nil {
			return fail(e)
		}
		if saved != nil && saved.Namespace != "" {
			explicit := false
			fs.Visit(func(f *flag.Flag) {
				if f.Name == "namespace" {
					explicit = true
				}
			})
			if !explicit {
				*ns = saved.Namespace
			}
		}
		var p analyze.Plan
		var cgroupPools []analyze.CgroupPool
		switch sub {
		case "upgrade":
			p, e = analyze.Upgrade(ctx, set, *from, *to)
			if e == nil && *cgroupEvidence != "" {
				cgroupPools, e = analyze.ReadCgroups(*cgroupEvidence)
				if e == nil {
					e = analyze.AttachCgroups(&p, set, cgroupPools, *to)
				}
			}
		case "aks":
			var project analyze.ProjectProfile
			project, e = analyze.ReadProfile(*profile)
			if e == nil {
				p, e = analyze.Project(ctx, set, project)
			}
		case "migrate":
			p, e = analyze.Migration(set, *from, *to)
		default:
			return fail(fmt.Errorf("unknown plan subcommand"))
		}
		if e != nil {
			return fail(e)
		}
		if sub == "upgrade" || sub == "aks" {
			analyze.AttachReadiness(&p, set, *ns)
			if e = analyze.AttachDockerfiles(ctx, &p, *source, *dockerfile); e != nil {
				return fail(e)
			}
			analyze.BuildMatrix(&p)
			if *after != "" {
				proposed, err := manifest.Load(ctx, *after)
				if err != nil {
					return fail(err)
				}
				if err = analyze.CompareManifests(ctx, &p, set, proposed, *ns); err != nil {
					return fail(err)
				}
				if *networkReview {
					current := network.EnvironmentInput{Set: set, FlowFile: *flows, CaptureFile: *flowCapture,
						Scope: network.InputScope{Environment: "current", InputKind: "manifest", Namespace: *ns, PoliciesKnown: *networkInventory}}
					if saved != nil {
						current.Scope.InputKind = "snapshot"
						current.Scope.SnapshotSource = saved.Source()
						current.Scope.PoliciesKnown = *networkInventory && len(saved.Gaps) == 0 && len(saved.Redacted) == 0
					}
					target := network.EnvironmentInput{Set: proposed, FlowFile: *afterFlows, CaptureFile: *afterFlowCapture,
						Scope: network.InputScope{Environment: "target", InputKind: "manifest", Namespace: *ns, PoliciesKnown: *networkInventory}}
					result, err := network.CompareEnvironments(ctx, current, target, network.CompareOptions{})
					if err != nil {
						return fail(err)
					}
					p.Network = &result
					p.Matrix = append(p.Matrix, analyze.NetworkMatrix(result)...)
					if *format != "json" {
						p.Unchecked = append(p.Unchecked, captureScopeDifferenceNotes(result, *lang)...)
					}
					if *impactEvidence != "" {
						var evidence analyze.ImpactEvidence
						if err := workloadreview.ReadJSON(*impactEvidence, "impact evidence", &evidence); err != nil {
							return fail(err)
						}
						impact, err := analyze.ReviewImpact(ctx, set, proposed, *ns, result, evidence,
							analyze.NodePoolImpactContext{Pools: cgroupPools, Cgroups: p.Cgroup, Actions: p.Actions})
						if err != nil {
							return fail(err)
						}
						p.ImpactReview = &impact
						p.Matrix = append(p.Matrix, impact.Matrix...)
						p.Unchecked = append(p.Unchecked, impact.Unchecked...)
					}
				}
				if *runtimeReview || *runtimeEvidence != "" {
					var evidence analyze.RuntimeEvidence
					if *runtimeEvidence != "" {
						if err := workloadreview.ReadJSON(*runtimeEvidence, "runtime evidence", &evidence); err != nil {
							return fail(err)
						}
					}
					result, err := analyze.ReviewRuntime(ctx, set, proposed, evidence, cgroupPools)
					if err != nil {
						return fail(err)
					}
					p.RuntimeReview = &result
					p.Matrix = append(p.Matrix, result.Matrix...)
					p.Unchecked = append(p.Unchecked, result.Unchecked...)
				}
				if *platformEvidence != "" {
					var evidence analyze.PlatformEvidence
					if err := workloadreview.ReadJSON(*platformEvidence, "platform evidence", &evidence); err != nil {
						return fail(err)
					}
					result, err := analyze.ReviewPlatform(ctx, set, proposed, *ns, evidence)
					if err != nil {
						return fail(err)
					}
					p.PlatformReview = &result
					p.Matrix = append(p.Matrix, result.Matrix...)
					p.Unchecked = append(p.Unchecked, result.Unchecked...)
				}
				if *assuranceEvidence != "" {
					var evidence analyze.AssuranceEvidence
					if err := workloadreview.ReadJSON(*assuranceEvidence, "assurance evidence", &evidence); err != nil {
						return fail(err)
					}
					result, err := analyze.ReviewAssurance(ctx, set, proposed, *ns, evidence)
					if err != nil {
						return fail(err)
					}
					p.AssuranceReview = &result
					p.Matrix = append(p.Matrix, result.Matrix...)
					p.Unchecked = append(p.Unchecked, result.Unchecked...)
				}
			}
		}
		if saved != nil {
			for _, gap := range saved.Gaps {
				p.Unchecked = append(p.Unchecked, gap.Resource+": "+gap.Reason)
			}
			p.Unchecked = append(p.Unchecked, "Snapshot annotations and literal configuration values may be redacted")
			if len(saved.Redacted) > 0 || len(saved.Gaps) > 0 {
				for i := range p.Transitions {
					p.Transitions[i].Status = "cannot_compare"
					p.Transitions[i].Evidence += "; snapshot redaction or collection gaps limit comparison"
				}
				for i := range p.Matrix {
					if p.Matrix[i].Topic == "finding-transition" {
						p.Matrix[i].Status = "cannot_compare"
						p.Matrix[i].Evidence += "; snapshot redaction or collection gaps limit comparison"
					}
				}
			}
		}
		return emit(out, errOut, p, *format, 0, *lang)
	case "mcp":
		if fs.NArg() != 0 || (*input == "" && *snapshot == "") {
			return fail(fmt.Errorf("mcp requires --input or --snapshot"))
		}
		c := mcpserver.Config{Input: *input, Snapshot: *snapshot, Chart: *chart, Values: *values, Flows: *flows, Namespace: *ns, Profile: *profile}
		goSource, err := configuredGoSource(dependencySource)
		if err != nil {
			return fail(err)
		}
		if (goSource != nil || dependencyInventory) && !dependencyReview {
			return fail(fmt.Errorf("MCP dependency options require --dependency-review"))
		}
		if (reviewProject != "" || reviewEnvironment != "") && !dependencyReview && *reviewTarget == "" {
			return fail(fmt.Errorf("MCP report labels require --dependency-review or --review-target"))
		}
		if err := (network.InputScope{Project: reviewProject, Environment: reviewEnvironment}).ValidateIdentity(); err != nil {
			return fail(err)
		}
		if err := (network.InputScope{Environment: reviewTargetEnvironment}).ValidateIdentity(); err != nil {
			return fail(err)
		}
		if dependencyReview {
			current := workloadreview.Input{Source: *input, Flows: *flows, FlowCapture: *flowCapture, Namespace: *ns, PolicyInventory: dependencyInventory, SourceCode: goSource,
				Project: reviewProject, Environment: reviewEnvironment}
			if current.Source == "" {
				current.Snapshot = *snapshot
			}
			c.DependencyReview = &current
		}
		if *reviewTarget != "" {
			c.ReviewTarget, c.ReviewTargetFlows, c.ReviewPolicyInventory = *reviewTarget, *reviewTargetFlows, *reviewPolicyInventory
			c.ReviewCapture, c.ReviewTargetCapture = *flowCapture, *reviewTargetCapture
			c.ReviewProject, c.ReviewEnvironment, c.ReviewTargetEnvironment = reviewProject, reviewEnvironment, reviewTargetEnvironment
		}
		if *allowCluster {
			explicitNS := false
			fs.Visit(func(f *flag.Flag) {
				if f.Name == "namespace" {
					explicitNS = true
				}
			})
			if !explicitNS {
				return fail(fmt.Errorf("MCP collection requires explicit --namespace"))
			}
			if *kubecontext == "" || *kubeconfig == "" {
				return fail(fmt.Errorf("MCP collection requires explicit kubeconfig/context"))
			}
			c.Cluster = &collection
		}
		if e := mcpserver.RunConfigured(ctx, c); e != nil {
			return fail(e)
		}
		return 0
	default:
		return fail(fmt.Errorf("unknown command; use --help"))
	}
}
func emit(out, errOut io.Writer, v any, format string, code int, langs ...string) int {
	lang := language(langs)
	if format == "html" {
		if e := writeHTML(out, v, lang); e != nil {
			fmt.Fprintln(errOut, e)
			return 2
		}
		return code
	}
	if format == "markdown" {
		if e := writeMarkdown(out, v, lang); e != nil {
			fmt.Fprintln(errOut, e)
			return 2
		}
		return code
	}
	if format == "text" {
		data, e := json.Marshal(v)
		if e != nil {
			fmt.Fprintln(errOut, e)
			return 2
		}
		var value any
		if e = json.Unmarshal(data, &value); e != nil {
			fmt.Fprintln(errOut, e)
			return 2
		}
		if handled, e := writeTextReview(out, value, lang); handled {
			if e != nil {
				fmt.Fprintln(errOut, e)
				return 2
			}
			return code
		}
	}

	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if e := enc.Encode(v); e != nil {
		fmt.Fprintln(errOut, e)
		return 2
	}
	return code
}
