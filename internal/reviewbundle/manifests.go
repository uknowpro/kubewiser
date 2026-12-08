package reviewbundle

import (
	"cmp"
	"context"
	"errors"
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
		if src.Manifest != "" || len(src.Manifests) == 0 {
			return set, fmt.Errorf("%s requires one manifest or a nonempty manifest list", role)
		}
		if len(src.Manifests) > maxManifestFiles {
			return set, fmt.Errorf("%s.manifests exceeds the %d-file limit (%d files)", role, maxManifestFiles, len(src.Manifests))
		}
		files = slices.Clone(src.Manifests)
		slices.Sort(files)
	}
	seenPaths := map[string]bool{}
	type location struct {
		role      string
		doc, line int
	}
	seenResources := map[[4]string]location{}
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
		raw, err := run.readManifestInput(root, filename, role, inputRole, manifest.MaxTotal-total)
		if err != nil {
			return set, err
		}
		total += len(raw)
		// File roles preserve locations without exposing names from the checkout.
		part, err := manifest.DecodeWithResourceLimit(ctx, raw, inputRole, manifest.MaxResources-len(set.Resources))
		if err != nil {
			if contextErr := CheckContext(ctx); contextErr != nil {
				return set, contextErr
			}
			switch {
			case errors.Is(err, manifest.ErrDocumentLimit):
				return set, fmt.Errorf("%s exceeds the %d-document limit", inputRole, manifest.MaxResources)
			case errors.Is(err, manifest.ErrResourceLimit):
				return set, fmt.Errorf("%s exceeds the %d-resource limit for %s manifests", inputRole, manifest.MaxResources, role)
			default:
				return set, fmt.Errorf("%s could not be decoded", inputRole)
			}
		}
		if len(part.Issues) != 0 {
			issue := part.Issues[0]
			if issue.Line > 0 {
				return set, fmt.Errorf("%s is malformed at document %d line %d (%s)", inputRole, issue.Document, issue.Line, issue.Code)
			}
			return set, fmt.Errorf("%s is malformed at document %d (%s)", inputRole, issue.Document, issue.Code)
		}
		if len(part.Resources) == 0 {
			return set, fmt.Errorf("%s contains no manifest resources", inputRole)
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
					if previous, ok := seenResources[key]; ok {
						return set, fmt.Errorf("%s contains a duplicate resource at document %d line %d, first declared in %s document %d line %d",
							inputRole, resource.Document, resource.Line, previous.role, previous.doc, previous.line)
					}
					seenResources[key] = location{inputRole, resource.Document, resource.Line}
				}
			}
		}
		set.Resources = append(set.Resources, part.Resources...)
		set.Inputs = append(set.Inputs, part.Inputs...)
	}
	return set, nil
}

func (run *Prepared) readManifestInput(root *os.Root, filename, side, role string, remaining int) ([]byte, error) {
	data, err := run.readInput(root, filename, role, min(manifest.MaxFile, remaining))
	if errors.Is(err, errRegularSizeLimit) {
		if remaining < manifest.MaxFile {
			return nil, fmt.Errorf("%s exceeds the %d-byte total input limit for %s manifests", role, manifest.MaxTotal, side)
		}
		return nil, fmt.Errorf("%s exceeds the %d-byte per-file limit", role, manifest.MaxFile)
	}
	return data, err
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
