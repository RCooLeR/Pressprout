// Package jobs executes registered background work with durable delivery state.
package jobs

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Consumer binds a durable registration to its handler. A handler must be
// idempotent by event ID, and complete only while holding its attempt token.
// ModuleOwner marks an activation-gated consumer of publication events.
type Consumer struct {
	Name        string
	ModuleOwner string
	Handle      func(context.Context, storage.OutboxDelivery) (storage.OutboxDelivery, error)
}

// PublicationJournal registers the local publication transition journal.
func PublicationJournal(store *storage.Store) Consumer {
	return Consumer{Name: storage.PublicationJournalConsumer, Handle: store.JournalOutboxDelivery}
}

// RunOutbox dispatches one available attempt to the registered consumer.
func RunOutbox(ctx context.Context, store *storage.Store, siteID, workerID uuid.UUID, consumer Consumer) (storage.OutboxDelivery, error) {
	var delivery storage.OutboxDelivery
	var err error
	if consumer.ModuleOwner == "" {
		delivery, err = store.ClaimOutboxDelivery(ctx, siteID, workerID, consumer.Name)
	} else {
		delivery, err = store.ClaimOwnedPublicationOutboxDelivery(ctx, consumer.ModuleOwner, siteID, workerID, consumer.Name)
		if errors.Is(err, storage.ErrModuleDisabled) {
			return storage.OutboxDelivery{}, storage.ErrNotFound
		}
	}
	if err != nil || delivery.State != "leased" {
		return delivery, err
	}
	result, err := consumer.Handle(ctx, delivery)
	if err == nil {
		return result, nil
	}
	if errors.Is(err, storage.ErrConflict) {
		return storage.OutboxDelivery{}, storage.ErrNotFound
	}
	if errors.Is(err, storage.ErrModuleDisabled) && consumer.ModuleOwner != "" {
		return releaseDisabledClaim(ctx, store, delivery)
	}
	if ctx.Err() != nil {
		return storage.OutboxDelivery{}, ctx.Err()
	}
	if consumer.ModuleOwner == "" {
		result, err = store.FailOutboxDelivery(ctx, delivery, "handler_failed")
	} else {
		result, err = store.FailOwnedOutboxDelivery(ctx, consumer.ModuleOwner, delivery, "handler_failed")
		if errors.Is(err, storage.ErrModuleDisabled) {
			return releaseDisabledClaim(ctx, store, delivery)
		}
	}
	if errors.Is(err, storage.ErrConflict) {
		return storage.OutboxDelivery{}, storage.ErrNotFound
	}
	return result, err
}

func releaseDisabledClaim(ctx context.Context, store *storage.Store, delivery storage.OutboxDelivery) (storage.OutboxDelivery, error) {
	// Deactivation is not a handler failure. Surrender the lease and leave
	// the event eligible when a worker next sees an active module.
	if err := store.ReleaseDisabledModuleClaim(ctx, delivery); err != nil && !errors.Is(err, storage.ErrConflict) {
		return storage.OutboxDelivery{}, err
	}
	return storage.OutboxDelivery{}, storage.ErrNotFound
}
