package reviewbundle

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

const maxManifestFiles = 64

func (run *Prepared) readManifests(ctx context.Context, root *os.Root, role string, src source) (manifest.Set, error) {
	var set manifest.Set
	files := []string{src.Manifest}
	list := src.Manifests != nil
	if list {
		if src.Manifest != "" || len(src.Manifests) == 0 || len(src.Manifests) > maxManifestFiles {
			return set, fmt.Errorf("%s requires one manifest or a list of 1–%d manifests", role, maxManifestFiles)
		}
		files = slices.Clone(src.Manifests)
		slices.Sort(files)
	}
	seenPaths := map[string]bool{}
	seenResources := map[[4]string]bool{}
	total := 0
	for index, filename := range files {
		if err := CheckContext(ctx); err != nil {
			return set, err
		}
		inputRole := role + ".manifest"
		if list {
			inputRole += "." + strconv.Itoa(index+1)
		}
		extension := strings.ToLower(filepath.Ext(filename))
		if extension != ".yaml" && extension != ".yml" && extension != ".json" {
			return set, fmt.Errorf("%s must use .yaml, .yml or .json", inputRole)
		}
		path := strings.ToLower(filename)
		if seenPaths[path] {
			return set, fmt.Errorf("%s repeats a manifest path", inputRole)
		}
		seenPaths[path] = true
		raw, err := run.readInput(root, filename, inputRole, min(manifest.MaxFile, manifest.MaxTotal-total))
		if err != nil {
			return set, err
		}
		total += len(raw)
		// File roles preserve locations without exposing names from the checkout.
		part, err := manifest.Decode(ctx, raw, inputRole)
		if err != nil || len(part.Resources) == 0 || len(part.Issues) != 0 ||
			len(set.Resources)+len(part.Resources) > manifest.MaxResources {
			if err := CheckContext(ctx); err != nil {
				return set, err
			}
			return set, fmt.Errorf("%s is empty, malformed or exceeds analysis limits", inputRole)
		}
		if list {
			for _, resource := range part.Resources {
				object := resource.Object
				metadata := manifest.Map(object["metadata"])
				group, _, versioned := strings.Cut(manifest.String(object, "apiVersion"), "/")
				if !versioned {
					group = ""
				}
				key := [4]string{group, manifest.String(object, "kind"), cmp.Or(manifest.String(metadata, "namespace"), run.profile.Namespace), manifest.String(metadata, "name")}
				if key[1] != "" && key[3] != "" {
					if seenResources[key] {
						return set, fmt.Errorf("%s contains a duplicate resource at document %d line %d", inputRole, resource.Document, resource.Line)
					}
					seenResources[key] = true
				}
			}
		}
		set.Resources = append(set.Resources, part.Resources...)
		set.Inputs = append(set.Inputs, part.Inputs...)
	}
	return set, nil
}

func manifestRoles(side string, seen map[string]bool, indexed int) bool {
	if indexed == 0 {
		return seen[side+".manifest"]
	}
	if seen[side+".manifest"] {
		return false
	}
	for index := 1; index <= indexed; index++ {
		if !seen[side+".manifest."+strconv.Itoa(index)] {
			return false
		}
	}
	return true
}
