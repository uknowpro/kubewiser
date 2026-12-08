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
