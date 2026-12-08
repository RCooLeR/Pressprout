package modules

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// JobConsumers binds registry declarations to the host's outbox lifecycle.
func JobConsumers(registry *extension.Registry, store *storage.Store) []jobs.Consumer {
	specs := registry.Consumers()
	consumers := make([]jobs.Consumer, 0, len(specs))
	for _, spec := range specs {
		owner, ok := registry.ConsumerOwner(spec.ID)
		if !ok {
			continue
		}
		consumers = append(consumers, jobs.Consumer{
			Name: spec.ID, ModuleOwner: owner,
			Handle: func(ctx context.Context, claim storage.OutboxDelivery) (storage.OutboxDelivery, error) {
				event, err := store.OwnedModulePublicationEvent(ctx, owner, claim, spec.ContentType)
				if err != nil {
					return storage.OutboxDelivery{}, err
				}
				var data []byte
				if event.TypeKey == spec.ContentType {
					data, err = registry.RunConsumer(ctx, spec.ID, preparePublication(event))
					if err != nil {
						return storage.OutboxDelivery{}, err
					}
				}
				return store.CompleteOwnedModuleProjection(ctx, owner, spec.ProjectionStorage == extension.OwnedProjectionStorage, claim, event, spec.ContentType, spec.ProjectionVersion, data)
			},
		})
	}
	return consumers
}

func preparePublication(event storage.ModulePublication) extension.Publication {
	return extension.Publication{
		SiteID: event.SiteID, EventID: event.EventID, ContentID: event.ContentID,
		Name: event.Name, TypeKey: event.TypeKey, Locale: event.Locale, Version: event.Version,
		Revision: event.Revision, Generation: event.Generation, Public: event.Public,
		Text: rendering.ArticleText(event.Body),
	}
}

type RebuildReceipt struct {
	Processed int        `json:"processed"`
	Recorded  int        `json:"recorded"`
	NextAfter *uuid.UUID `json:"next_after,omitempty"`
}

// Rebuild replaces missing or stale data for a bounded page of live publications.
// It neither resets delivery history nor exposes old generations during repair.
func Rebuild(ctx context.Context, store *storage.Store, registry *extension.Registry, consumer string, siteID, after uuid.UUID, limit int) (RebuildReceipt, error) {
	spec, ok := registry.Consumer(consumer)
	owner, owned := registry.ConsumerOwner(consumer)
	if !ok || !owned {
		return RebuildReceipt{}, storage.ErrNotFound
	}
	if limit < 1 || limit > 100 {
		return RebuildReceipt{}, storage.ErrInvalid
	}
	ids, err := store.OwnedModuleProjectionCandidates(ctx, owner, siteID, after, spec.ContentType, limit+1)
	if err != nil {
		return RebuildReceipt{}, err
	}
	var receipt RebuildReceipt
	if len(ids) > limit {
		next := ids[limit-1]
		receipt.NextAfter = &next
		ids = ids[:limit]
	}
	for _, id := range ids {
		event, err := store.CurrentOwnedModulePublication(ctx, owner, siteID, id, spec.ContentType)
		receipt.Processed++
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return RebuildReceipt{}, err
		}
		data, err := registry.RunConsumer(ctx, spec.ID, preparePublication(event))
		if err != nil {
			return RebuildReceipt{}, err
		}
		err = store.RebuildOwnedModuleProjection(ctx, owner, spec.ProjectionStorage == extension.OwnedProjectionStorage, spec.ID, spec.ContentType, spec.ProjectionVersion, event, data)
		if errors.Is(err, storage.ErrConflict) {
			continue
		}
		if err != nil {
			return RebuildReceipt{}, err
		}
		receipt.Recorded++
	}
	return receipt, nil
}
