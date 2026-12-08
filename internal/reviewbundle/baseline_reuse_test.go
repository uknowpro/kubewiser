package reviewbundle

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

func TestBaselineReusePrerequisites(t *testing.T) {
	known := Metadata{
		Project: "demo-app", Namespace: "demo",
		BeforeRef: strings.Repeat("a", 40), AfterRef: strings.Repeat("b", 40),
		ToolVersion: "v1", ToolCommit: strings.Repeat("c", 40),
		GitHub:      &GitHubRun{Repository: "example/kubewiser", PullRequest: 10, RunID: 20, RunAttempt: 1},
		EvaluatedAt: time.Date(2026, 12, 8, 23, 30, 0, 0, time.UTC),
		Inputs: []InputDigest{
			{Role: "profile", SHA256: "profile"}, {Role: "gate", SHA256: "gate"},
			{Role: "before.manifest", SHA256: "manifest"}, {Role: "before.flows", SHA256: "flows"},
			{Role: "before.flow_capture", SHA256: "scope"}, {Role: "after.manifest", SHA256: "candidate"},
		},
		Artifacts: []Artifact{{Name: "baseline.json", SHA256: "baseline"}, {Name: "candidate.json", SHA256: "candidate"}},
	}
	for _, tc := range []struct {
		name  string
		edit  func(*Metadata)
		want  []string
		roles []string
	}{
		{
			name: "candidate and attempt change",
			edit: func(m *Metadata) {
				m.AfterRef = strings.Repeat("d", 40)
				m.GitHub.Repository = "Example/Kubewiser"
				m.GitHub.PullRequest++
				m.GitHub.RunID++
				m.GitHub.RunAttempt++
				m.Inputs[5].SHA256 = "another-candidate"
				m.Artifacts[1].SHA256 = "another-candidate"
				m.EvaluatedAt = m.EvaluatedAt.Add(10 * time.Minute)
			},
		},
		{name: "same instant in a different time zone", edit: func(m *Metadata) {
			m.EvaluatedAt = m.EvaluatedAt.In(time.FixedZone("UTC+9", 9*60*60))
		}},
		{name: "different UTC gate date", edit: func(m *Metadata) { m.EvaluatedAt = m.EvaluatedAt.Add(time.Hour) },
			want: []string{"gate_date_changed"}},
		{name: "different checked-out baseline", edit: func(m *Metadata) { m.BeforeRef = strings.Repeat("e", 40) },
			want: []string{"baseline_commit_changed"}},
		{name: "different repository", edit: func(m *Metadata) { m.GitHub.Repository = "other/kubewiser" },
			want: []string{"repository_changed"}},
		{name: "different review scope", edit: func(m *Metadata) { m.Namespace = "other" },
			want: []string{"review_scope_changed"}},
		{name: "local refs lack verified checkout provenance", edit: func(m *Metadata) { m.GitHub = nil },
			want: []string{"checkout_source_unverified"}},
		{name: "different tool version", edit: func(m *Metadata) { m.ToolVersion = "v2" },
			want: []string{"analysis_tool_changed"}},
		{name: "unidentified build", edit: func(m *Metadata) { m.ToolCommit = "unknown" },
			want: []string{"analysis_build_unidentified", "analysis_tool_changed"}},
		{name: "different tool commit", edit: func(m *Metadata) { m.ToolCommit = strings.Repeat("f", 40) },
			want: []string{"analysis_tool_changed"}},
		{name: "changed inputs and removed capture", edit: func(m *Metadata) {
			m.Inputs[0].SHA256 = "changed-profile"
			m.Inputs[1].SHA256 = "changed-gate"
			m.Inputs[3].SHA256 = "changed-flows"
			m.Inputs = slices.Delete(m.Inputs, 4, 5)
		}, want: []string{"baseline_inputs_changed"}, roles: []string{"before.flow_capture", "before.flows", "gate", "profile"}},
		{name: "changed rendering", edit: func(m *Metadata) {
			m.Helm = []HelmEvidence{{Environment: "before", RenderedSHA256: "rendered-baseline"}}
		}, want: []string{"baseline_rendering_changed"}},
		{name: "changed external renderer", edit: func(m *Metadata) {
			m.ExternalRenders = []ExternalRenderEvidence{{Environment: "before", Tool: "helm", Version: "v1"}}
		}, want: []string{"baseline_rendering_changed"}},
		{name: "different verified baseline report bytes", edit: func(m *Metadata) { m.Artifacts[0].SHA256 = "other" },
			want: []string{"baseline_report_changed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := known
			changed.Inputs = slices.Clone(known.Inputs)
			changed.Artifacts = slices.Clone(known.Artifacts)
			run := *known.GitHub
			changed.GitHub = &run
			tc.edit(&changed)
			got := assessBaselineReuse(known, changed)
			status := "compatible"
			if len(tc.want) > 0 {
				status = "recheck"
			}
			if got.Status != status || !slices.Equal(got.Reasons, tc.want) || !slices.Equal(got.ChangedInputs, tc.roles) {
				t.Fatalf("unexpected baseline compatibility: %+v", got)
			}
		})
	}
}

func BenchmarkReviewBaselineAnalysis(b *testing.B) {
	repo := filepath.Join("..", "..")
	profile := filepath.Join(repo, "docs", "examples", "network-migration", "review-profile-hubble.json")
	ctx := b.Context()
	prepared, err := Prepare(ctx, profile, repo, repo)
	if err != nil {
		b.Fatal(err)
	}
	input := prepared.profile.Before
	files := []string{input.Manifest, input.Flows, input.FlowCapture}
	for _, extraPods := range []int{0, 100} {
		b.Run(fmt.Sprintf("extra-pods-%d", extraPods), func(b *testing.B) {
			before := repo
			if extraPods > 0 {
				before = b.TempDir()
				for _, name := range files {
					source, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(name)))
					if err != nil {
						b.Fatal(err)
					}
					for i := range extraPods {
						switch name {
						case input.Manifest:
							source = fmt.Appendf(source, "\n---\napiVersion: v1\nkind: Pod\nmetadata: {name: repeat-%d, namespace: demo}\nspec:\n  containers:\n    - name: app\n      image: example.invalid/demo-app:1\n      env:\n        - {name: API_URL, value: 'http://internal-api:80'}\n", i)
						case input.Flows:
							source = fmt.Appendf(source, "\n{\"flow\":{\"source\":{\"namespace\":\"demo\",\"pod_name\":\"repeat-%d\"},\"destination\":{\"namespace\":\"demo\",\"pod_name\":\"api-0\"},\"verdict\":\"FORWARDED\",\"l4\":{\"TCP\":{\"destination_port\":8080}}}}\n", i)
						}
					}
					path := filepath.Join(before, filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						b.Fatal(err)
					}
					if err := os.WriteFile(path, source, 0600); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.Run("read-and-hash", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					root, err := os.OpenRoot(before)
					if err != nil {
						b.Fatal(err)
					}
					for _, name := range files {
						raw, err := readRegular(root, filepath.FromSlash(name), manifest.MaxFile)
						if err != nil || len(digest(raw)) != 64 {
							root.Close()
							b.Fatalf("bad baseline digest: %v", err)
						}
					}
					if err := root.Close(); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("recompute", func(b *testing.B) {
				b.ReportAllocs()
				now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
				for b.Loop() {
					fresh := Prepared{profile: prepared.profile}
					inventory, err := fresh.inspect(ctx, before, "before", input)
					if err != nil {
						b.Fatal(err)
					}
					baseline, err := network.CompareInventory(inventory, inventory, network.CompareOptions{Required: prepared.gate.Required})
					if err != nil {
						b.Fatal(err)
					}
					network.ApplyGate(&baseline, prepared.gate, now)
					network.RedactComparisonAddresses(&baseline)
					if baseline.Gate.RequiredRows == 0 || len(baseline.Rows) <= extraPods {
						b.Fatal("baseline was not evaluated")
					}
				}
			})
		})
	}
}
