package render

import (
	"fmt"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
)

func checkDeps(c *chart.Chart) error {
	requested := c.Metadata.Dependencies
	if c.Lock != nil && len(c.Lock.Dependencies) != len(requested) {
		return fmt.Errorf("chart %q lock entries do not match its dependency declarations", c.Name())
	}
	available := make(map[string][]*chart.Chart)
	for _, child := range c.Dependencies() {
		available[child.Name()] = append(available[child.Name()], child)
	}
	selected := make(map[*chart.Chart]bool)
	declared := make(map[string]bool)
	for i, want := range requested {
		declared[want.Name] = true
		var pin *chart.Dependency
		if c.Lock != nil {
			pin = c.Lock.Dependencies[i]
			if pin == nil || pin.Name != want.Name || pin.Version == "" {
				return fmt.Errorf("chart %q lock entry %d does not match dependency %q", c.Name(), i+1, want.Name)
			}
		}
		local := available[want.Name]
		if len(local) == 0 {
			return fmt.Errorf("chart %q is missing vendored dependency %q for version %q; place the unpacked chart under charts/",
				c.Name(), want.Name, want.Version)
		}
		var chosen *chart.Chart
		for _, child := range local {
			if !chartutil.IsCompatibleRange(want.Version, child.Metadata.Version) {
				continue
			}
			if chosen != nil {
				return fmt.Errorf("chart %q has multiple vendored copies of dependency %q matching %q; retain the intended chart under charts/",
					c.Name(), want.Name, want.Version)
			}
			chosen = child
		}
		if chosen == nil {
			return fmt.Errorf("chart %q has no vendored copy of dependency %q matching %q; supply the required version under charts/",
				c.Name(), want.Name, want.Version)
		}
		if pin != nil && !chartutil.IsCompatibleRange(pin.Version, chosen.Metadata.Version) {
			return fmt.Errorf("chart %q dependency %q has vendored version %q, which does not match locked version %q; supply the locked chart under charts/",
				c.Name(), want.Name, chosen.Metadata.Version, pin.Version)
		}
		selected[chosen] = true
	}
	for _, child := range c.Dependencies() {
		if declared[child.Name()] && !selected[child] {
			return fmt.Errorf("chart %q has an unused vendored copy of dependency %q at version %q; retain the declared versions under charts/",
				c.Name(), child.Name(), child.Metadata.Version)
		}
		if err := checkDeps(child); err != nil {
			return err
		}
	}
	return nil
}
