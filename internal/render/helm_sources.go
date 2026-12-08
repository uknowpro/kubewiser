package render

import (
	"fmt"
	"path"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
)

func chartSourcePaths(root *chart.Chart) (map[string]string, error) {
	// Helm retains the Chart.yaml bytes when it loads a subchart and copies it
	// for an alias. These bytes identify the directory in the original chart.
	directories := make(map[*byte]string)
	for _, file := range root.Raw {
		if path.Base(file.Name) == "Chart.yaml" && len(file.Data) != 0 {
			directories[&file.Data[0]] = path.Dir(file.Name)
		}
	}
	paths := make(map[string]string)
	seen := make(map[string]bool)
	var add func(*chart.Chart) error
	add = func(current *chart.Chart) error {
		logical := current.ChartFullPath()
		if seen[logical] {
			return fmt.Errorf("Helm charts resolve to the same name %q; use distinct dependency aliases", logical)
		}
		seen[logical] = true
		for _, file := range current.Raw {
			if file.Name != "Chart.yaml" || len(file.Data) == 0 {
				continue
			}
			if directory, ok := directories[&file.Data[0]]; ok {
				prefix := path.Join(root.Name(), directory)
				for _, template := range current.Templates {
					paths[path.Join(logical, template.Name)] = path.Join(prefix, template.Name)
				}
				for _, file := range current.Files {
					if strings.HasPrefix(file.Name, "crds/") {
						paths[path.Join(logical, file.Name)] = path.Join(prefix, file.Name)
					}
				}
			}
			break
		}
		for _, child := range current.Dependencies() {
			if err := add(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := add(root); err != nil {
		return nil, err
	}
	return paths, nil
}
