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
	states, err := store.ModuleAdminStates(ctx, authority)
	if err != nil {
		return result, err
	}
	active := make(map[storage.ModulePackage]int64, len(states))
	for _, state := range states {
		active[state.ModulePackage] = state.Generation
	}
	for _, binding := range extension.DescribeAdminModules(s.registry).Modules {
		if generation, ok := active[binding.Package]; ok {
			result.Modules = append(result.Modules, AdminModule{binding, strconv.FormatInt(generation, 10)})
		}
	}
	return result, nil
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
