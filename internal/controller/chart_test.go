package controller

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/render"
)

func TestMonitoringChartIsOptional(t *testing.T) {
	path := filepath.Join(t.TempDir(), "values.yaml")
	opts := render.Options{Chart: filepath.Join("..", "..", "charts", "kubewiser"), Values: path, Release: "kubewiser", Namespace: "demo", Target: "1.33"}
	for _, enabled := range []string{"false", "true"} {
		values := "image: {repository: example.invalid/kubewiser, tag: test}\nmonitoring: {enabled: " + enabled + ", alertsEnabled: true}\n"
		if err := os.WriteFile(path, []byte(values), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := render.Render(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[string]bool{}
		for _, r := range result.Set.Resources {
			kinds[manifest.String(r.Object, "kind")] = true
		}
		if !kinds["Deployment"] || !kinds["Role"] || kinds["ClusterRole"] ||
			kinds["ServiceMonitor"] != (enabled == "true") || kinds["PrometheusRule"] != (enabled == "true") {
			t.Fatalf("enabled %s rendered %v", enabled, kinds)
		}
	}
}
