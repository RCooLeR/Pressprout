package rendering

import "slices"

// NavigationLocations returns the locations used by compiled entry templates.
func (r *Renderer) NavigationLocations() []string {
	locations := map[string]bool{"primary": true}
	for _, key := range r.navigation {
		if key != "" {
			locations[key] = true
		}
	}
	result := make([]string, 0, len(locations))
	for key := range locations {
		result = append(result, key)
	}
	slices.Sort(result)
	return result
}
