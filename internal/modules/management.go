package modules

import (
	"context"

	"github.com/google/uuid"
	"pressprout/internal/diagnostics"
	"pressprout/internal/storage"
	"pressprout/pkg/extension"
)

// ManagementService binds computation to native scoped aggregate transactions.
// A module callback never receives a store, session token or transaction handle.
type ManagementService struct {
	registry *extension.Registry
	store    *storage.Store
}

func NewManagementService(registry *extension.Registry, store *storage.Store) *ManagementService {
	return &ManagementService{registry, store}
}

func (s *ManagementService) Run(ctx context.Context, authority storage.ModuleManagementAuthority, in storage.ModuleManagementRequest) (storage.ModuleManagementReceipt, error) {
	binding, known := s.registry.Management(in.Command)
	if !known {
		return storage.ModuleManagementReceipt{}, storage.ErrNotFound
	}
	prepared, err := s.store.PrepareModuleManagement(ctx, authority, in, binding.Package)
	if err != nil {
		return storage.ModuleManagementReceipt{}, err
	}
	if prepared.Receipt != nil {
		return *prepared.Receipt, nil
	}
	if prepared.Snapshot.Version > 0 {
		if err := s.registry.ValidateAggregate(ctx, preparedAggregate(s.registry, in.Command), prepared.Snapshot); err != nil {
			return storage.ModuleManagementReceipt{}, storage.ErrInvalid
		}
	}
	finish := diagnostics.StartModuleAction(ctx, binding.Owner, in.Command)
	change, err := s.registry.RunManagement(ctx, in.Command, extension.ManagementInput{SiteID: authority.SiteID, ActorID: authority.ActorID, RecordID: in.RecordID, Payload: in.Payload, Current: prepared.Snapshot})
	if finish != nil {
		finish(err)
	}
	if err != nil {
		return storage.ModuleManagementReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return storage.ModuleManagementReceipt{}, err
	}
	return s.store.CommitModuleManagement(ctx, prepared, change)
}

func preparedAggregate(registry *extension.Registry, command string) string {
	binding, _ := registry.Management(command)
	return binding.Aggregate.ID
}

func (s *ManagementService) Read(ctx context.Context, authority storage.ModuleManagementAuthority, aggregate string, id uuid.UUID) (extension.AggregateSnapshot, error) {
	binding, known := s.registry.Aggregate(aggregate)
	if !known {
		return extension.AggregateSnapshot{}, storage.ErrNotFound
	}
	return s.store.ReadOwnedAggregate(ctx, authority, aggregate, id, binding.Package)
}

func ManagementSessionAuthority(site, actor uuid.UUID, token string) (storage.ModuleManagementAuthority, error) {
	digest, err := moduleSessionDigest(token)
	if err != nil {
		return storage.ModuleManagementAuthority{}, err
	}
	return storage.ModuleManagementAuthority{SiteID: site, ActorID: actor, SessionDigest: &digest}, nil
}
