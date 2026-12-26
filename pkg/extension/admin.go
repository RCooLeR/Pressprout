package extension

import (
	"slices"
)

type AdminModuleCommand struct {
	ID        string `json:"id"`
	Aggregate string `json:"aggregate"`
}
type AdminModuleBinding struct {
	Package            ModulePackage        `json:"package"`
	RequiredCapability string               `json:"required_capability,omitempty"`
	Aggregates         []string             `json:"aggregates"`
	Commands           []AdminModuleCommand `json:"commands"`
}
type AdminBuildManifest struct {
	API     string               `json:"api"`
	Version int                  `json:"version"`
	Modules []AdminModuleBinding `json:"modules"`
}

// DescribeAdminModules uses the registry's canonical package identities directly;
// this is not another cross-language approximation of their fingerprints.
func DescribeAdminModules(registry *Registry) AdminBuildManifest {
	result := AdminBuildManifest{API: "pressprout.admin", Version: 1, Modules: []AdminModuleBinding{}}
	if registry == nil {
		return result
	}
	for _, manifest := range registry.Manifests() {
		if manifest.ID == "core.content" {
			continue
		}
		binding := AdminModuleBinding{RequiredCapability: manifest.AdminCapability, Aggregates: []string{}, Commands: []AdminModuleCommand{}}
		for _, pkg := range registry.Packages() {
			if pkg.ID == manifest.ID {
				binding.Package = pkg
				break
			}
		}
		for _, aggregate := range manifest.Aggregates {
			binding.Aggregates = append(binding.Aggregates, aggregate.ID)
		}
		for _, command := range manifest.Management {
			binding.Commands = append(binding.Commands, AdminModuleCommand{ID: command.ID, Aggregate: command.Aggregate})
		}
		slices.Sort(binding.Aggregates)
		slices.SortFunc(binding.Commands, func(a, b AdminModuleCommand) int {
			if a.ID < b.ID {
				return -1
			}
			if a.ID > b.ID {
				return 1
			}
			return 0
		})
		result.Modules = append(result.Modules, binding)
	}
	return result
}

// ModuleAdminCapability returns the capability required to access a module's
// admin screens, aggregates, and management commands, defaulting to "settings".
func (r *Registry) ModuleAdminCapability(owner string) string {
	if r == nil {
		return "settings"
	}
	for _, manifest := range r.ordered {
		if manifest.ID == owner {
			if manifest.AdminCapability != "" {
				return manifest.AdminCapability
			}
			return "settings"
		}
	}
	return "settings"
}
