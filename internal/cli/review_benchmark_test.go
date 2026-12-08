package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uknowpro/kubewiser/internal/reviewbundle"
)

func BenchmarkReviewPipeline(b *testing.B) {
	for _, count := range []int{0, 100} {
		b.Run(fmt.Sprintf("extra-pods-%d", count), func(b *testing.B) {
			root, profile := reviewBenchmarkFixture(b, count)
			ctx := b.Context()
			before, after := strings.Repeat("a", 40), strings.Repeat("b", 40)
			now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
			prepared, err := reviewbundle.Prepare(ctx, profile, root, root)
			if err != nil {
				b.Fatal(err)
			}
			result, err := prepared.Compare(before, after, reviewbundle.GitHubRun{}, now)
			if err != nil || result.ExitCode != 1 {
				b.Fatalf("invalid benchmark review (%v)", err)
			}
			render := func(ko, en io.Writer) error {
				if err := writeHTML(ko, comparisonReviewView(result.CandidateReport, "ko"), "ko"); err != nil {
					return err
				}
				return writeHTML(en, comparisonReviewView(result.CandidateReport, "en"), "en")
			}
			var ko, en bytes.Buffer
			if err := render(&ko, &en); err != nil {
				b.Fatal(err)
			}
			parent := b.TempDir()
			verifyPath := filepath.Join(parent, "verify")
			if _, err := result.Save(verifyPath, ko.Bytes(), en.Bytes()); err != nil {
				b.Fatal(err)
			}
			b.Run("prepare", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := reviewbundle.Prepare(ctx, profile, root, root); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("compare", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := prepared.Compare(before, after, reviewbundle.GitHubRun{}, now); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("render-html", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if err := render(io.Discard, io.Discard); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("save", func(b *testing.B) {
				b.ReportAllocs()
				output := filepath.Join(parent, "trial")
				for b.Loop() {
					metadata, err := result.Save(output, ko.Bytes(), en.Bytes())
					if err != nil {
						b.Fatal(err)
					}
					b.StopTimer()
					for _, artifact := range metadata.Artifacts {
						if err := os.Remove(filepath.Join(output, artifact.Name)); err != nil {
							b.Fatal(err)
						}
					}
					if err := os.Remove(filepath.Join(output, "review.json")); err != nil {
						b.Fatal(err)
					}
					if err := os.Remove(output); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				}
			})
			b.Run("verify", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := reviewbundle.Verify(verifyPath); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}

func reviewBenchmarkFixture(b *testing.B, count int) (root, profile string) {
	b.Helper()
	root = b.TempDir()
	dir := filepath.Join(root, "docs", "examples", "network-migration")
	var pods, flows bytes.Buffer
	for i := range count {
		fmt.Fprintf(&pods, "\n---\napiVersion: v1\nkind: Pod\nmetadata: {name: bench-%d, namespace: demo}\nspec:\n  containers:\n    - name: app\n      image: example.invalid/demo-app:1\n      env:\n        - {name: API_URL, value: 'http://internal-api:80'}\n", i)
		fmt.Fprintf(&flows, "{\"flow\":{\"source\":{\"namespace\":\"demo\",\"pod_name\":\"bench-%d\"},\"destination\":{\"namespace\":\"demo\",\"pod_name\":\"api-0\"},\"verdict\":\"FORWARDED\",\"l4\":{\"TCP\":{\"destination_port\":8080}}}}\n", i)
	}
	for _, name := range []string{"before.yaml", "after.yaml"} {
		pilotWrite(b, filepath.Join(dir, name), append(pilotRead(b, filepath.Join(pilotExample, name)), pods.Bytes()...))
	}
	savedFlows := append(pilotRead(b, filepath.Join(pilotExample, "before.jsonl")), '\n')
	pilotWrite(b, filepath.Join(dir, "before.jsonl"), append(savedFlows, flows.Bytes()...))
	for _, name := range []string{"review-profile.json", "ci-gate.json"} {
		pilotWrite(b, filepath.Join(dir, name), pilotRead(b, filepath.Join(pilotExample, name)))
	}
	return root, filepath.Join(dir, "review-profile.json")
}

func BenchmarkReviewHistory(b *testing.B) {
	for _, scenario := range []struct {
		bundles, extraPods int
	}{{50, 0}, {50, 100}, {500, 0}} {
		name := fmt.Sprintf("bundles-%d-extra-pods-%d", scenario.bundles, scenario.extraPods)
		b.Run(name, func(b *testing.B) {
			root, profile := reviewBenchmarkFixture(b, scenario.extraPods)
			prepared, err := reviewbundle.Prepare(b.Context(), profile, root, root)
			if err != nil {
				b.Fatal(err)
			}
			now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
			result, err := prepared.Compare(strings.Repeat("a", 40), strings.Repeat("b", 40), reviewbundle.GitHubRun{}, now)
			if err != nil {
				b.Fatal(err)
			}
			var ko, en bytes.Buffer
			if err := writeHTML(&ko, comparisonReviewView(result.CandidateReport, "ko"), "ko"); err != nil {
				b.Fatal(err)
			}
			if err := writeHTML(&en, comparisonReviewView(result.CandidateReport, "en"), "en"); err != nil {
				b.Fatal(err)
			}
			archive := b.TempDir()
			var bundleBytes int
			for i := range scenario.bundles {
				name := filepath.Join(archive, fmt.Sprintf("result-%04d", i))
				saved, err := result.Save(name, ko.Bytes(), en.Bytes())
				if err != nil {
					b.Fatal(err)
				}
				if i == 0 {
					for _, file := range saved.Artifacts {
						bundleBytes += file.Bytes
					}
				}
			}
			const pageSize = 20
			b.ReportAllocs()
			for b.Loop() {
				found, err := reviewbundle.List(archive, reviewbundle.HistoryFilter{Limit: pageSize})
				if err != nil || len(found.Entries) != pageSize || len(found.Invalid) != 0 {
					b.Fatalf("unexpected history: %d rows, %d invalid (%v)", len(found.Entries), len(found.Invalid), err)
				}
			}
			b.ReportMetric(float64(bundleBytes), "payload-bytes/bundle")
		})
	}
}
