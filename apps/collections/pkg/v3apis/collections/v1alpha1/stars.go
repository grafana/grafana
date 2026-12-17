// Hand-written helpers for the generated StarsSpec, as in pkg/apis.

package v1alpha1

import (
	"slices"
	"strings"
)

func (stars *StarsSpec) Add(group, kind, name string) {
	for i, r := range stars.Resource {
		if r.Group == group && r.Kind == kind {
			stars.Resource[i].Names = append(r.Names, name)
			stars.Normalize()
			return
		}
	}

	// Add the resource kind
	stars.Resource = append(stars.Resource, StarsResource{
		Group: group,
		Kind:  kind,
		Names: []string{name},
	})
	stars.Normalize()
}

func (stars *StarsSpec) Remove(group, kind, name string) {
	for i, r := range stars.Resource {
		if r.Group == group && r.Kind == kind {
			idx := slices.Index(r.Names, name)
			if idx < 0 {
				return // does not exist
			}
			r.Names = append(r.Names[:idx], r.Names[idx+1:]...)
			stars.Resource[i].Names = r.Names
			if len(r.Names) == 0 {
				stars.Normalize()
			}
			return
		}
	}
}

// Makes sure everything is in sorted order
func (stars *StarsSpec) Normalize() {
	resources := make([]StarsResource, 0, len(stars.Resource))
	for _, r := range stars.Resource {
		if len(r.Names) > 0 {
			unique := make([]string, 0, len(r.Names))
			found := make(map[string]bool, len(r.Names))
			for _, name := range r.Names {
				if !found[name] {
					unique = append(unique, name)
					found[name] = true
				}
			}
			r.Names = unique
			resources = append(resources, r)
		}
	}
	slices.SortFunc(resources, func(a StarsResource, b StarsResource) int {
		return strings.Compare(a.Group+a.Kind, b.Group+b.Kind)
	})
	if len(resources) == 0 {
		resources = nil
	}
	stars.Resource = resources
}
