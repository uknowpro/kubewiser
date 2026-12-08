package render

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func TestOfflineHelm(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "templates"), 0700)
	os.WriteFile(filepath.Join(dir, "Chart.yaml"), []byte("apiVersion: v2\nname: test\nversion: 1.0.0\n"), 0600)
	os.WriteFile(filepath.Join(dir, "values.schema.json"), []byte(`{"$ref":"http://127.0.0.1:1/not-requested"}`), 0600)
	os.WriteFile(filepath.Join(dir, "templates", "cm.yaml"), []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}\ndata:\n  kube: {{ .Capabilities.KubeVersion.Version | quote }}\n  lookup: {{ (lookup \"v1\" \"Secret\" \"default\" \"x\") | toJson | quote }}\n"), 0600)
	r, e := Render(context.Background(), Options{Chart: dir, Release: "example", Namespace: "ns", Target: "1.32.0"})
	if e != nil || len(r.Set.Resources) != 1 {
		t.Fatal(r, e)
	}
	if r.Set.Resources[0].Object["metadata"].(map[string]any)["name"] != "example" {
		t.Fatal(r)
	}
	if len(r.Unchecked) == 0 {
		t.Fatal("missing coverage")
	}
}

func TestSnapshotRendersCapturedTemplatesAndCRDs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		filename := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("Chart.yaml", "apiVersion: v2\nname: fixture\nversion: 0.1.0\n")
	write("crds/widgets.yaml", "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: widgets.example.invalid}\n")
	write("templates/widget.yaml", "apiVersion: example.invalid/v1\nkind: Widget\nmetadata: {name: {{ .Release.Name }}}\n")
	ctx := context.Background()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	snapshot, err := SnapshotChart(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	write("templates/widget.yaml", "this later edit does not belong to the snapshot")
	out, err := snapshot.Render(ctx, Options{Release: "example", Namespace: "demo", Target: "1.32.0"}, nil)
	if err != nil || len(out.Set.Resources) != 2 || len(out.Set.Issues) != 0 {
		t.Fatalf("unexpected results: %+v (%v)", out, err)
	}
	for _, resource := range out.Set.Resources {
		switch manifest.String(resource.Object, "kind") {
		case "Widget":
			if resource.File != "helm:fixture/templates/widget.yaml" || !strings.HasSuffix(resource.ID(), "/example") {
				t.Errorf("unexpected custom resource: %+v", resource)
			}
		case "CustomResourceDefinition":
			if !strings.HasSuffix(resource.File, "/crds/widgets.yaml") {
				t.Errorf("missing CRD source: %+v", resource)
			}
		default:
			t.Errorf("unexpected resource: %+v", resource)
		}
	}
}

func TestOfflineHelmVendoredVersionsAndTemplateLocations(t *testing.T) {
	for _, scenario := range []struct {
		name, requirement, locked, first, extra, want string
	}{
		{name: "missing", requirement: "~1.2.0", locked: "1.2.3", want: "missing vendored dependency \"widget\""},
		{name: "wrong version", requirement: "~1.2.0", first: "2.0.0", want: "no vendored copy of dependency \"widget\" matching"},
		{name: "ambiguous version", requirement: "~1.2.0", first: "1.2.3", extra: "1.2.4", want: "multiple vendored copies of dependency \"widget\""},
		{name: "unused incompatible copy", requirement: "~1.2.0", first: "1.2.3", extra: "2.0.0", want: "unused vendored copy of dependency \"widget\""},
		{name: "different locked version", requirement: "~1.2.0", locked: "1.2.3", first: "1.2.4", want: "does not match locked version \"1.2.3\""},
		{name: "valid unlocked local version", requirement: "~1.2.0", first: "1.2.3"},
		{name: "matching lock and aliased local version", requirement: "~1.2.0", locked: "1.2.3", first: "1.2.3"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, body string) {
				t.Helper()
				filename := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filename, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			const repo = "https://example.invalid/private-chart-location"
			write("Chart.yaml", "apiVersion: v2\nname: parent\nversion: 0.1.0\ndependencies:\n"+
				"- name: widget\n  alias: widgets-upstream\n  version: \""+scenario.requirement+"\"\n  repository: "+repo+"\n")
			if scenario.locked != "" {
				write("Chart.lock", "dependencies:\n- name: widget\n  repository: "+repo+"\n  version: "+scenario.locked+"\n")
			}
			const vendor = "charts/저장된 하위차트"
			for _, child := range []struct{ directory, version string }{{vendor, scenario.first}, {"charts/extra-widget", scenario.extra}} {
				if child.version == "" {
					continue
				}
				write(child.directory+"/Chart.yaml", "apiVersion: v2\nname: widget\nversion: "+child.version+"\n")
				write(child.directory+"/crds/widgets.yaml", "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: widgets.example.invalid}\n")
				write(child.directory+"/templates/widget.yaml", "apiVersion: example.invalid/v1\nkind: Widget\nmetadata: {name: {{ .Chart.Name }}}\n")
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			snapshot, err := SnapshotChart(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			result, err := snapshot.Render(t.Context(), Options{Release: "review", Namespace: "demo", Target: "1.32.0"}, nil)
			if scenario.want != "" {
				if err == nil || !strings.Contains(err.Error(), scenario.want) || strings.Contains(err.Error(), repo) {
					t.Fatalf("wanted %q with no repository URL, got %v", scenario.want, err)
				}
				return
			}
			if err != nil || len(result.Set.Resources) != 2 || len(result.Set.Issues) != 0 {
				t.Fatalf("unexpected render: %+v (%v)", result.Set, err)
			}
			for _, resource := range result.Set.Resources {
				switch manifest.String(resource.Object, "kind") {
				case "Widget":
					if resource.File != "helm:parent/"+vendor+"/templates/widget.yaml" || !strings.HasSuffix(resource.ID(), "/widgets-upstream") {
						t.Fatalf("aliased custom resource has incorrect evidence: %+v", resource)
					}
				case "CustomResourceDefinition":
					if resource.File != "helm:parent/"+vendor+"/crds/widgets.yaml" {
						t.Fatalf("subchart CRD has incorrect evidence: %+v", resource)
					}
				default:
					t.Fatalf("unexpected resource: %+v", resource)
				}
			}
		})
	}
}
