package network

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func TestLiteralGoSourceHintsUseDeclaredWorkload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.go")
	contents := "package app\nimport web \"net/http\"\nfunc send(url string) { web.Get(url); web.Get(\"https://example.org/path\") }"
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte("apiVersion: v1\nkind: Pod\nmetadata: {name: demo, namespace: example}"), "demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Inspect(ctx, EnvironmentInput{Set: set, SourceCode: &GoSourceInput{Path: path, WorkloadID: "/Pod/example/demo"}})
	if err != nil || len(report.Dependencies) != 1 || report.Dependencies[0].Destination.Name != "example.org" ||
		report.Dependencies[0].Evidence[0].Line != 3 || len(report.Unchecked) != 1 {
		t.Fatalf("source hints %+v: %v", report, err)
	}
}
