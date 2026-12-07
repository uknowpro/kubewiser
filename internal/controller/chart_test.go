package controller

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/render"
)

func TestMonitoringChartIsOptional(t *testing.T) {
	path := filepath.Join(t.TempDir(), "values.yaml")
	opts := render.Options{Chart: filepath.Join("..", "..", "charts", "kubewiser"), Values: path, Release: "kubewiser", Namespace: "demo", Target: "1.33"}
	for _, tc := range []struct {
		monitoring string
		alerts     string
	}{{"false", "true"}, {"true", "false"}, {"true", "true"}} {
		values := "image: {repository: example.invalid/kubewiser, tag: test}\nmonitoring: {enabled: " + tc.monitoring + ", alertsEnabled: " + tc.alerts + "}\n"
		if err := os.WriteFile(path, []byte(values), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := render.Render(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[string]map[string]any{}
		for _, r := range result.Set.Resources {
			kinds[manifest.String(r.Object, "kind")] = r.Object
		}
		enabled := tc.monitoring == "true"
		if kinds["Deployment"] == nil || kinds["Role"] == nil || kinds["RoleBinding"] == nil ||
			kinds["ClusterRole"] != nil || kinds["ClusterRoleBinding"] != nil ||
			(kinds["Service"] != nil) != enabled || (kinds["ServiceMonitor"] != nil) != enabled ||
			(kinds["PrometheusRule"] != nil) != (enabled && tc.alerts == "true") {
			t.Fatalf("monitoring %s, alerts %s rendered %v", tc.monitoring, tc.alerts, kinds)
		}
		if rule := kinds["PrometheusRule"]; rule != nil {
			groups := manifest.Slice(manifest.At(rule, "spec", "groups"))
			if len(groups) != 1 {
				t.Fatalf("expected one Prometheus rule group, got %v", groups)
			}
			rules := manifest.Slice(manifest.Map(groups[0])["rules"])
			metricsPerRule := map[string]int{
				"KubewiserRequiredPathReviewBlocked": 2,
				"KubewiserReviewRepeatedFailures":    1,
				"KubewiserReviewEvidenceStale":       3,
			}
			if len(rules) != len(metricsPerRule) {
				t.Fatalf("unexpected Prometheus rules: %v", rules)
			}
			for _, entry := range rules {
				alert := manifest.Map(entry)
				name, expr := manifest.String(alert, "alert"), manifest.String(alert, "expr")
				count := metricsPerRule[name]
				if count == 0 || strings.Count(expr, `{namespace="demo",service="kubewiser-metrics"}`) != count {
					t.Fatalf("rule %s has an unscoped expression: %s", name, expr)
				}
				delete(metricsPerRule, name)
			}
		}
		var grants []string
		for _, raw := range manifest.Slice(kinds["Role"]["rules"]) {
			rule := manifest.Map(raw)
			groups, resources, verbs := manifest.Slice(rule["apiGroups"]), manifest.Slice(rule["resources"]), manifest.Slice(rule["verbs"])
			if len(groups) != 1 || len(resources) != 1 || len(verbs) != 1 {
				t.Fatalf("unexpected Role rule: %v", rule)
			}
			grants = append(grants, groups[0].(string)+"/"+resources[0].(string)+":"+verbs[0].(string))
		}
		slices.Sort(grants)
		if manifest.At(kinds["Role"], "metadata", "namespace") != "demo" || !slices.Equal(grants, []string{
			"/configmaps:get", "assurance.kubewiser.io/networkreviews/status:update", "assurance.kubewiser.io/networkreviews:list",
		}) {
			t.Fatalf("unexpected namespaced Role grants: %v", grants)
		}
	}
}
