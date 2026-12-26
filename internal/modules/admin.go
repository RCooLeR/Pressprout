package modules

import (
	"context"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

type AdminModule struct {
	extension.AdminModuleBinding
	Generation string `json:"generation"`
}
type AdminCatalog struct {
	SiteID  uuid.UUID     `json:"site_id"`
	UserID  uuid.UUID     `json:"user_id"`
	Modules []AdminModule `json:"modules"`
}

func (s *Service) AdminCatalog(ctx context.Context, authority storage.ModuleManagementAuthority) (AdminCatalog, error) {
	result := AdminCatalog{SiteID: authority.SiteID, UserID: authority.ActorID, Modules: []AdminModule{}}
	store, ok := s.store.(*storage.Store)
	if !ok {
		return result, storage.ErrInvalid
	}
	states, grant, err := store.ModuleAdminStatesWithGrant(ctx, authority)
	if err != nil {
		return result, err
	}
	active := make(map[storage.ModulePackage]int64, len(states))
	for _, state := range states {
		active[state.ModulePackage] = state.Generation
	}
	isSettingsOperator := grant.Access().Site(storage.CapSettings)
	for _, binding := range extension.DescribeAdminModules(s.registry).Modules {
		generation, ok := active[binding.Package]
		if !ok {
			continue
		}
		reqCap := storage.Capability(s.registry.ModuleAdminCapability(binding.Package.ID))
		if !isSettingsOperator && (reqCap == storage.CapSettings || !grant.Access().Anywhere(reqCap)) {
			continue
		}
		result.Modules = append(result.Modules, AdminModule{binding, strconv.FormatInt(generation, 10)})
	}
	if !isSettingsOperator && len(result.Modules) == 0 {
		return AdminCatalog{}, storage.ErrModuleManagementForbidden
	}
	return result, nil
}

// RequiredCapability reports the capability required for an aggregate or command.
func (s *Service) RequiredCapability(operation string, command bool) storage.Capability {
	if s == nil || s.registry == nil {
		return storage.CapSettings
	}
	if command {
		if binding, ok := s.registry.Management(operation); ok {
			return storage.Capability(s.registry.ModuleAdminCapability(binding.Owner))
		}
		return storage.CapSettings
	}
	if binding, ok := s.registry.Aggregate(operation); ok {
		return storage.Capability(s.registry.ModuleAdminCapability(binding.Owner))
	}
	return storage.CapSettings
}

// HasAnyAdminAccess reports whether access satisfies at least one registered
// module's required admin capability.
func (s *Service) HasAnyAdminAccess(acc storage.Access) bool {
	if acc.Site(storage.CapSettings) {
		return true
	}
	if s == nil || s.registry == nil {
		return false
	}
	for _, binding := range extension.DescribeAdminModules(s.registry).Modules {
		reqCap := storage.Capability(s.registry.ModuleAdminCapability(binding.Package.ID))
		if reqCap != storage.CapSettings && acc.Anywhere(reqCap) {
			return true
		}
	}
	return false
}

// CheckAdminPackage is an optional client precondition, never authorization.
func (s *Service) CheckAdminPackage(operation string, command bool, provided string) bool {
	if provided == "" {
		return true
	}
	var pkg extension.ModulePackage
	if command {
		binding, ok := s.registry.Management(operation)
		if !ok {
			return false
		}
		pkg = binding.Package
	} else {
		binding, ok := s.registry.Aggregate(operation)
		if !ok {
			return false
		}
		pkg = binding.Package
	}
	return provided == pkg.ID+"@"+pkg.Version+"#"+pkg.Digest
}
