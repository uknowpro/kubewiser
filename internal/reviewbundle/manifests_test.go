package reviewbundle

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func TestManifestByteLimits(t *testing.T) {
	dir := t.TempDir()
	input := []byte("a valid-sized fixture\n")
	if err := os.WriteFile(filepath.Join(dir, "input.yaml"), input, 0600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "oversize.yaml")
	if err := os.WriteFile(big, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, manifest.MaxFile+1); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var run Prepared
	got, err := run.readManifestInput(root, "input.yaml", "after", "after.manifest.5", len(input))
	if err != nil || !bytes.Equal(got, input) {
		t.Fatalf("input at the remaining byte limit was rejected: %v", err)
	}
	for _, tc := range []struct {
		name      string
		remaining int
		want      string
	}{
		{"oversize.yaml", manifest.MaxTotal, "after.manifest.5 exceeds the 16777216-byte per-file limit"},
		{"input.yaml", len(input) - 1, "after.manifest.5 exceeds the 67108864-byte total input limit for after manifests"},
	} {
		got, err := run.readManifestInput(root, tc.name, "after", "after.manifest.5", tc.remaining)
		if got != nil || err == nil || err.Error() != tc.want {
			t.Fatalf("wrong byte limit result for %s: %v", tc.name, err)
		}
	}
	if len(run.inputs) != 1 {
		t.Fatalf("failed inputs were recorded: %+v", run.inputs)
	}
}

func TestManifestFileAndResourceLimits(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, body []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	list := func(start, count int) []byte {
		body := []byte("apiVersion: v1\nkind: List\nitems:\n")
		for i := start; i < start+count; i++ {
			body = fmt.Appendf(body, "- {apiVersion: v1, kind: ConfigMap, metadata: {name: object-%d}}\n", i)
		}
		return body
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	parse := func(files ...string) (manifest.Set, error) {
		t.Helper()
		run := Prepared{profile: profile{Namespace: "demo"}}
		return run.readManifests(t.Context(), root, "after", source{Manifests: files})
	}

	var files []string
	for i := range maxManifestFiles {
		name := fmt.Sprintf("file-%02d.yaml", i)
		write(name, list(i, 1))
		files = append(files, name)
	}
	accepted, err := parse(files...)
	if err != nil || len(accepted.Resources) != maxManifestFiles {
		t.Fatalf("exact file limit did not pass: %d resources (%v)", len(accepted.Resources), err)
	}
	if _, err := parse(append(slices.Clone(files), "not-read.yaml")...); err == nil ||
		err.Error() != "after.manifests exceeds the 64-file limit (65 files)" {
		t.Fatalf("file limit was not identified: %v", err)
	}

	write("large.yaml", list(0, manifest.MaxResources-1))
	write("tail.yaml", list(manifest.MaxResources-1, 1))
	accepted, err = parse("tail.yaml", "large.yaml")
	if err != nil || len(accepted.Resources) != manifest.MaxResources || accepted.Inputs[1].File != "after.manifest.2" {
		t.Fatalf("exact resource limit did not pass: %d resources (%v)", len(accepted.Resources), err)
	}
	write("tail.yaml", list(manifest.MaxResources-1, 2))
	partial, err := parse("tail.yaml", "large.yaml")
	if len(partial.Resources) != manifest.MaxResources-1 || err == nil ||
		err.Error() != "after.manifest.2 exceeds the 10000-resource limit for after manifests" {
		t.Fatalf("combined resource limit lost its attribution: %d resources (%v)", len(partial.Resources), err)
	}

	write("documents.yaml", []byte(strings.Repeat("---\n", manifest.MaxResources+1)))
	if _, err := parse("documents.yaml"); err == nil || err.Error() != "after.manifest.1 exceeds the 10000-document limit" {
		t.Fatalf("separate document limit was not identified: %v", err)
	}
}
